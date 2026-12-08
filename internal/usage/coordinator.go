package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"home-hub-cloud/internal/outbound"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"

	"github.com/google/uuid"
)

var ErrUnavailable = errors.New("刷新队列暂不可用")

const refreshPhaseTTL = time.Minute

type ClientFactory func(mode, proxyURL, globalURL string) (*http.Client, error)

type CoordinatorOptions struct {
	Providers      map[string]providers.Provider
	Client         ClientFactory
	DefaultProxy   string
	AutoInterval   time.Duration
	PhaseHeartbeat time.Duration
	Now            func() time.Time
}

type Coordinator struct {
	ctx             context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	store           *store.Store
	providers       map[string]providers.Provider
	client          ClientFactory
	defaultProxy    string
	defaultInterval time.Duration
	phaseHeartbeat  time.Duration
	now             func() time.Time
	settingsChanged chan struct{}

	mu       sync.Mutex
	closed   bool
	jobs     int
	flights  map[string]*flight
	gates    map[string]*accountGate
	pending  map[string][]byte
	upstream chan struct{}

	commitMu    sync.Mutex
	eventsMu    sync.Mutex
	current     store.Snapshot
	listeners   map[chan Event]struct{}
	lastPhase   Event
	lastPhaseAt time.Time
}

type flight struct {
	done   chan struct{}
	result outcome
}

type accountGate struct {
	lock chan struct{}
	refs int
}

type outcome int

const (
	succeeded outcome = iota
	failed
	needsAuth
	skipped
)

type RefreshTarget struct {
	ProviderID string `json:"providerId"`
	AccountID  string `json:"accountId"`
}

type Event struct {
	Name string
	Data []byte
}

func NewCoordinator(parent context.Context, repo *store.Store, o CoordinatorOptions) (*Coordinator, error) {
	if o.Client == nil {
		return nil, errors.New("缺少出站客户端")
	}
	if o.AutoInterval <= 0 {
		o.AutoInterval = 15 * time.Minute
	}
	if o.PhaseHeartbeat <= 0 {
		o.PhaseHeartbeat = 15 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	ctx, cancel := context.WithCancel(parent)
	c := &Coordinator{
		ctx: ctx, cancel: cancel, store: repo, providers: o.Providers, client: o.Client,
		defaultProxy: o.DefaultProxy, defaultInterval: o.AutoInterval, phaseHeartbeat: o.PhaseHeartbeat,
		now: o.Now, settingsChanged: make(chan struct{}, 1),
		flights: make(map[string]*flight), gates: make(map[string]*accountGate),
		pending: make(map[string][]byte), upstream: make(chan struct{}, 4), listeners: make(map[chan Event]struct{}),
	}
	current, err := repo.LatestSnapshot(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		cancel()
		return nil, err
	}
	c.current = current
	if err := c.Rebuild(ctx); err != nil {
		cancel()
		return nil, err
	}
	c.wg.Add(1)
	go c.automatic()
	return c, nil
}

func (c *Coordinator) Close() {
	c.mu.Lock()
	c.closed = true
	c.cancel()
	c.mu.Unlock()
	c.wg.Wait()

	c.eventsMu.Lock()
	for ch := range c.listeners {
		close(ch)
		delete(c.listeners, ch)
	}
	c.eventsMu.Unlock()
}

func (c *Coordinator) Provider(id string) providers.Provider { return c.providers[id] }

func (c *Coordinator) Client(ctx context.Context, account store.Account) (*http.Client, error) {
	settings, err := c.Settings(ctx)
	if err != nil {
		return nil, err
	}
	return c.client(account.ProxyMode, account.ProxyURL, settings.GlobalProxyURL)
}

func (c *Coordinator) Snapshot() store.Snapshot {
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	return c.current
}

func (c *Coordinator) Subscribe() (store.Snapshot, <-chan Event, func()) {
	return c.subscribe(false)
}

// SubscribeWithRefreshPhase 将补发事件排在后续实时事件之前。
func (c *Coordinator) SubscribeWithRefreshPhase() (store.Snapshot, <-chan Event, func()) {
	return c.subscribe(true)
}

func (c *Coordinator) subscribe(replay bool) (store.Snapshot, <-chan Event, func()) {
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	ch := make(chan Event, 64)
	if c.ctx.Err() != nil {
		close(ch)
	} else {
		c.listeners[ch] = struct{}{}
		if replay {
			if event, ok := c.recentRefreshPhaseLocked(); ok {
				ch <- event
			}
		}
	}
	return c.current, ch, func() {
		c.eventsMu.Lock()
		defer c.eventsMu.Unlock()
		if _, ok := c.listeners[ch]; ok {
			delete(c.listeners, ch)
			close(ch)
		}
	}
}

// RecentRefreshPhase 返回尚在补发期限内的最近一条刷新阶段事件。
func (c *Coordinator) RecentRefreshPhase() (Event, bool) {
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	return c.recentRefreshPhaseLocked()
}

func (c *Coordinator) recentRefreshPhaseLocked() (Event, bool) {
	if c.lastPhase.Name == "" || c.now().Sub(c.lastPhaseAt) > refreshPhaseTTL {
		return Event{}, false
	}
	return Event{c.lastPhase.Name, slices.Clone(c.lastPhase.Data)}, true
}

func (c *Coordinator) broadcastLocked(event Event) {
	for ch := range c.listeners {
		select {
		case ch <- event:
		default:
			// 队列满时断开慢订阅者。重连时会立即收到最新已提交快照。
			delete(c.listeners, ch)
			close(ch)
		}
	}
}

func (c *Coordinator) phase(id, phase string) {
	data, _ := json.Marshal(struct {
		ID    string `json:"requestId"`
		Phase string `json:"phase"`
	}{id, phase})
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	c.lastPhase = Event{"refresh_phase", slices.Clone(data)}
	c.lastPhaseAt = c.now()
	c.broadcastLocked(Event{"refresh_phase", data})
}

func (c *Coordinator) Rebuild(ctx context.Context) error { return c.commit(ctx, false) }

func (c *Coordinator) commit(ctx context.Context, force bool) error {
	c.commitMu.Lock()
	defer c.commitMu.Unlock()
	records, err := c.store.Accounts(ctx)
	if err != nil {
		return err
	}
	snapshot, err := BuildSnapshot(records, c.now())
	if err != nil {
		return err
	}
	fingerprint, err := snapshot.Fingerprint()
	if err != nil {
		return err
	}
	current, committed, err := c.store.SaveSnapshot(ctx, snapshot.GeneratedAt, fingerprint, force, func(id uint32) ([]byte, error) {
		snapshot.ID = id
		return snapshot.Encode()
	})
	if err != nil {
		return err
	}
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	c.current = current
	if committed {
		c.broadcastLocked(Event{"usage_snapshot", current.Payload})
	}
	return nil
}

func (c *Coordinator) StartRefresh(target RefreshTarget) (string, error) {
	return c.startRefresh(target, true)
}

func (c *Coordinator) startRefresh(target RefreshTarget, force bool) (string, error) {
	c.mu.Lock()
	if c.closed || c.ctx.Err() != nil || c.jobs >= 64 {
		c.mu.Unlock()
		return "", ErrUnavailable
	}
	c.jobs++
	c.wg.Add(1)
	c.mu.Unlock()
	id := uuid.NewString()
	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			c.jobs--
			c.mu.Unlock()
		}()
		c.phase(id, "waiting")
		c.refreshJob(id, target, force)
	}()
	return id, nil
}

func (c *Coordinator) refreshJob(id string, target RefreshTarget, force bool) {
	c.phase(id, "querying")
	records, err := c.store.Accounts(c.ctx)
	if err != nil {
		c.phase(id, "failed")
		return
	}
	selected := make(chan string, len(records))
	for _, row := range records {
		if target.AccountID != "" {
			if row.ID == target.AccountID {
				selected <- row.ID
			}
		} else if row.Enabled && (target.ProviderID == "" || row.ProviderID == target.ProviderID) {
			selected <- row.ID
		}
	}
	count := len(selected)
	close(selected)
	if count == 0 && (target.AccountID != "" || target.ProviderID != "") {
		c.phase(id, "failed")
		return
	}
	results := make(chan outcome, count)
	var workers sync.WaitGroup
	for range min(count, cap(c.upstream)) {
		workers.Go(func() {
			for account := range selected {
				results <- c.refreshAccount(c.ctx, account, target.AccountID != "")
			}
		})
	}
	heartbeat := time.NewTicker(c.phaseHeartbeat)
	defer heartbeat.Stop()
	var successes, failures, authFailures int
	for range count {
		for {
			select {
			case <-heartbeat.C:
				c.phase(id, "querying")
				continue
			case result := <-results:
				switch result {
				case succeeded:
					successes++
				case needsAuth:
					authFailures++
				case failed:
					failures++
				}
			}
			break
		}
	}
	workers.Wait()
	c.phase(id, "transferring")
	if err := c.commit(c.ctx, force); err != nil {
		c.phase(id, "failed")
		return
	}
	phase := "done"
	switch {
	case authFailures > 0:
		phase = "auth_required"
	case successes > 0 && failures > 0:
		phase = "partial"
	case successes == 0:
		phase = "failed"
	}
	c.phase(id, phase)
}

func (c *Coordinator) refreshAccount(ctx context.Context, id string, includeDisabled bool) outcome {
	c.mu.Lock()
	if active := c.flights[id]; active != nil {
		c.mu.Unlock()
		select {
		case <-active.done:
			if active.result == skipped && includeDisabled {
				return c.refreshAccount(ctx, id, true)
			}
			return active.result
		case <-ctx.Done():
			return failed
		}
	}
	active := &flight{done: make(chan struct{})}
	c.flights[id] = active
	c.mu.Unlock()

	finish := func(result outcome) {
		c.mu.Lock()
		defer c.mu.Unlock()
		active.result = result
		delete(c.flights, id)
		close(active.done)
	}
	result := failed
	if err := c.WithAccount(ctx, id, func() error {
		select {
		case c.upstream <- struct{}{}:
			defer func() { <-c.upstream }()
		case <-ctx.Done():
			return ctx.Err()
		}
		result = c.fetchAccount(ctx, id, includeDisabled)
		// 在释放账号锁前结束本次合并，避免换绑后的首刷加入旧授权的结果。
		finish(result)
		return nil
	}); err != nil {
		finish(failed)
	}
	return result
}

// WithAccount 串行化账号刷新、凭据换发、管理员编辑和 OAuth 保存。
func (c *Coordinator) WithAccount(ctx context.Context, id string, run func() error) error {
	unlock, err := c.lockAccount(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	return run()
}

func (c *Coordinator) WithAccounts(ctx context.Context, ids []string, run func() error) error {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	for _, id := range slices.Compact(sorted) {
		unlock, err := c.lockAccount(ctx, id)
		if err != nil {
			return err
		}
		defer unlock()
	}
	return run()
}

func (c *Coordinator) lockAccount(ctx context.Context, id string) (func(), error) {
	c.mu.Lock()
	gate := c.gates[id]
	if gate == nil {
		gate = &accountGate{lock: make(chan struct{}, 1)}
		c.gates[id] = gate
	}
	gate.refs++
	c.mu.Unlock()

	release := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		gate.refs--
		if gate.refs == 0 {
			delete(c.gates, id)
		}
	}
	select {
	case gate.lock <- struct{}{}:
		if ctx.Err() == nil {
			return func() { <-gate.lock; release() }, nil
		}
		<-gate.lock
	case <-ctx.Done():
	}
	release()
	return nil, ctx.Err()
}

func (c *Coordinator) fetchAccount(ctx context.Context, id string, includeDisabled bool) outcome {
	record, err := c.store.Account(ctx, id)
	if err != nil {
		return failed
	}
	if !record.Enabled && !includeDisabled {
		return skipped
	}
	state := record.State
	state.LastAttemptAt = c.now().Unix()
	if err := c.savePending(ctx, id); err != nil {
		return c.recordFailure(ctx, id, state, &providers.Failure{Kind: providers.Persistence})
	}
	secret, err := c.store.Credential(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return c.recordFailure(ctx, id, state, &providers.Failure{Kind: providers.CredentialMissing})
	}
	if err != nil {
		return c.recordFailure(ctx, id, state, err)
	}
	defer clear(secret)
	var credential providers.Credentials
	if json.Unmarshal(secret, &credential) != nil {
		return c.recordFailure(ctx, id, state, &providers.Failure{Kind: providers.Unauthorized})
	}
	provider := c.Provider(record.ProviderID)
	if provider == nil {
		return c.recordFailure(ctx, id, state, errors.New("未知供应商"))
	}
	client, err := c.Client(ctx, record.Account)
	if err != nil {
		return c.recordFailure(ctx, id, state, err)
	}
	var rotated providers.Credentials
	data, err := provider.Fetch(ctx, client, credential, func(fresh providers.Credentials) error {
		rotated = fresh
		return c.persistCredential(ctx, id, fresh)
	})
	if err != nil {
		return c.recordFailure(ctx, id, state, err)
	}
	sanitizeResult(&data, credential, rotated)
	state.Status, state.Message, state.LastError = wireStatus(data.Status), data.Message, ""
	state.Meta, state.Windows = data.Meta, data.Windows
	state.LastSuccessAt = data.MeasuredAt
	if state.LastSuccessAt <= 0 {
		state.LastSuccessAt = c.now().Unix()
	}
	if c.store.SaveState(ctx, id, state) != nil {
		return failed
	}
	return succeeded
}

func sanitizeResult(data *quota.Result, credentials ...providers.Credentials) {
	var secrets []string
	for _, c := range credentials {
		for _, secret := range []string{c.Token, c.AccessToken, c.RefreshToken, c.IDToken} {
			if secret != "" {
				secrets = append(secrets, secret)
			}
		}
	}
	redacted := func(value string) string {
		for _, secret := range secrets {
			if strings.Contains(value, secret) {
				return ""
			}
		}
		return value
	}
	data.Message = redacted(data.Message)
	data.Meta.PlanName, data.Meta.PlanType, data.Meta.Source =
		redacted(data.Meta.PlanName), redacted(data.Meta.PlanType), redacted(data.Meta.Source)
	data.Windows = slices.Clone(data.Windows)
	for i := range data.Windows {
		w := &data.Windows[i]
		w.ID, w.Label, w.PoolID = redacted(w.ID), redacted(w.Label), redacted(w.PoolID)
		w.Kind, w.Unit, w.DisplayAmount = redacted(w.Kind), redacted(w.Unit), redacted(w.DisplayAmount)
		w.Display = nil
	}
}

func (c *Coordinator) recordFailure(ctx context.Context, id string, state store.State, err error) outcome {
	var failure *providers.Failure
	message := "暂时无法刷新供应商额度"
	if errors.As(err, &failure) {
		message = failure.Error()
	}
	state.LastError, state.Message = message, message
	result := failed
	switch {
	case providers.IsFailure(err, providers.CredentialMissing), providers.IsFailure(err, providers.Unauthorized),
		providers.IsFailure(err, providers.Reauthorize):
		state.Status, result = quota.AuthRequired, needsAuth
	default:
		state.Status = quota.Error
		if state.LastSuccessAt > 0 {
			state.Status = quota.Stale
		}
	}
	if c.store.SaveState(ctx, id, state) != nil {
		return failed
	}
	return result
}

func (c *Coordinator) persistCredential(ctx context.Context, id string, credential providers.Credentials) error {
	encoded, err := json.Marshal(credential)
	if err != nil {
		return store.ErrStorage
	}
	c.mu.Lock()
	c.pending[id] = encoded
	c.mu.Unlock()
	return c.savePending(ctx, id)
}

func (c *Coordinator) savePending(ctx context.Context, id string) error {
	c.mu.Lock()
	data := c.pending[id]
	c.mu.Unlock()
	if data == nil {
		return nil
	}
	// 上游接受换发后，即使服务正在关闭也先尝试保存新凭据。
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	defer cancel()
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.store.PutCredential(commit, id, data); err == nil {
			c.ForgetPending(id)
			return nil
		}
		if commit.Err() != nil {
			break
		}
	}
	// 暂时无法写库时，下次运行会先保存这份凭据，再向上游发起请求。
	return store.ErrStorage
}

func (c *Coordinator) ForgetPending(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.pending[id])
	delete(c.pending, id)
}

func ETag(s store.Snapshot) string { return fmt.Sprintf("\"%s-%d\"", s.Fingerprint, s.ID) }

func ValidateProxy(mode, url string) error {
	if mode != outbound.Custom && url != "" {
		_, err := outbound.ParseProxy(url)
		if err != nil {
			return err
		}
	}
	_, err := outbound.Resolve(mode, url, "")
	return err
}
