package usage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"home-hub-cloud/internal/outbound"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/providers"

	"github.com/google/uuid"
)

var (
	ErrOAuthInput    = errors.New("OAuth 账号、供应商或代理配置无效")
	ErrOAuthConflict = errors.New("当前授权状态无法执行此操作")
	ErrOAuthUpstream = errors.New("暂时无法完成供应商授权")
)

type OAuthStart struct {
	ProviderID  string  `json:"providerId"`
	AccountID   string  `json:"accountId"`
	DisplayName *string `json:"displayName"`
	ProxyMode   *string `json:"proxyMode"`
	ProxyURL    *string `json:"proxyUrl"`
	Region      string  `json:"region"`
}

type OAuthView struct {
	FlowID                  string          `json:"flowId"`
	ProviderID              string          `json:"providerId"`
	Status                  string          `json:"status"`
	VerificationURL         string          `json:"verificationUrl,omitempty"`
	VerificationURLComplete string          `json:"verificationUrlComplete,omitempty"`
	UserCode                string          `json:"userCode,omitempty"`
	IntervalSeconds         int64           `json:"intervalSeconds"`
	ExpiresAt               int64           `json:"expiresAt"`
	AccountID               string          `json:"accountId,omitempty"`
	Orgs                    []providers.Org `json:"orgs,omitempty"`
	Message                 string          `json:"message,omitempty"`
}

type oauthFlow struct {
	view       OAuthView
	request    OAuthStart
	account    store.Account
	driver     providers.DeviceProvider
	orgDriver  providers.OrgProvider
	client     *http.Client
	credential providers.Credentials
	targetOrg  providers.Org
	ctx        context.Context
	cancel     context.CancelFunc
	expires    time.Time
	finished   time.Time
}

type OAuthManager struct {
	ctx     context.Context
	cancel  context.CancelFunc
	repo    *store.Store
	refresh *Coordinator
	unit    time.Duration
	mu      sync.Mutex
	wg      sync.WaitGroup
	closed  bool
	flows   map[string]*oauthFlow
}

func NewOAuthManager(parent context.Context, repo *store.Store, refresh *Coordinator, pollUnit time.Duration) *OAuthManager {
	if pollUnit <= 0 {
		pollUnit = time.Second
	}
	ctx, cancel := context.WithCancel(parent)
	m := &OAuthManager{ctx: ctx, cancel: cancel, repo: repo, refresh: refresh,
		unit: pollUnit, flows: make(map[string]*oauthFlow)}
	m.wg.Go(m.clean)
	return m
}

func (m *OAuthManager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.flows)
}

func (m *OAuthManager) StartOAuth(ctx context.Context, in OAuthStart) (OAuthView, error) {
	account := store.Account{ID: uuid.NewString(), ProviderID: in.ProviderID, Enabled: true, ProxyMode: outbound.Inherit}
	if in.AccountID != "" {
		current, err := m.repo.Account(ctx, in.AccountID)
		if err != nil {
			return OAuthView{}, err
		}
		account = current.Account
		if in.ProviderID != "" && account.ProviderID != in.ProviderID {
			return OAuthView{}, ErrOAuthInput
		}
	}
	provider := m.refresh.Provider(account.ProviderID)
	driver, ok := provider.(providers.DeviceProvider)
	if !ok || (in.Region != "" && account.ProviderID != providers.Kimi) {
		return OAuthView{}, ErrOAuthInput
	}
	if account.ProviderID == providers.Kimi {
		region, ok := providers.NormalizeRegion(in.Region)
		if !ok {
			return OAuthView{}, ErrOAuthInput
		}
		if in.Region == "" && in.AccountID != "" {
			region = m.accountRegion(ctx, account.ID, region)
		}
		in.Region = region
	}
	if in.DisplayName != nil {
		name := strings.TrimSpace(*in.DisplayName)
		if name == "" || len(name) > 256 {
			return OAuthView{}, ErrOAuthInput
		}
		in.DisplayName = &name
	}
	applyOAuthOptions(&account, in)
	if err := ValidateProxy(account.ProxyMode, account.ProxyURL); err != nil {
		return OAuthView{}, ErrOAuthInput
	}
	if account.DisplayName == "" {
		account.DisplayName = provider.Descriptor().Name
	}
	client, err := m.refresh.Client(ctx, account)
	if err != nil {
		return OAuthView{}, err
	}
	orgDriver, _ := provider.(providers.OrgProvider)

	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return OAuthView{}, ErrUnavailable
	}
	m.cleanLocked(time.Now())
	var active int
	for _, f := range m.flows {
		if f.finished.IsZero() {
			if f.account.ID == account.ID {
				m.mu.Unlock()
				return OAuthView{}, ErrOAuthConflict
			}
			active++
		}
	}
	if active >= 32 {
		m.mu.Unlock()
		return OAuthView{}, ErrUnavailable
	}
	if len(m.flows) >= 128 {
		m.evictLocked()
	}
	flowCtx, cancel := context.WithCancel(m.ctx)
	f := &oauthFlow{
		view:    OAuthView{FlowID: uuid.NewString(), ProviderID: account.ProviderID, Status: "starting"},
		request: in, account: account, driver: driver, orgDriver: orgDriver, client: client,
		ctx: flowCtx, cancel: cancel,
	}
	m.flows[f.view.FlowID] = f
	m.wg.Add(1)
	m.mu.Unlock()
	defer m.wg.Done()

	code, err := m.requestCode(ctx, f)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || f.ctx.Err() != nil {
		f.cancel()
		delete(m.flows, f.view.FlowID)
		return OAuthView{}, ErrOAuthUpstream
	}
	m.beginPollingLocked(f, code)
	return cloneOAuthView(f.view), nil
}

func (m *OAuthManager) accountRegion(ctx context.Context, id, fallback string) string {
	data, err := m.repo.Credential(ctx, id)
	if err != nil {
		return fallback
	}
	defer clear(data)
	var c providers.Credentials
	if json.Unmarshal(data, &c) == nil {
		if region, ok := providers.NormalizeRegion(c.Region); c.Region != "" && ok {
			return region
		}
	}
	return fallback
}

func applyOAuthOptions(a *store.Account, in OAuthStart) {
	if in.DisplayName != nil {
		a.DisplayName = *in.DisplayName
	}
	if in.ProxyMode != nil {
		a.ProxyMode = *in.ProxyMode
	}
	if in.ProxyURL != nil {
		a.ProxyURL = strings.TrimSpace(*in.ProxyURL)
	}
}

func (m *OAuthManager) requestCode(caller context.Context, f *oauthFlow) (providers.DeviceCode, error) {
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	stop := context.AfterFunc(caller, cancel)
	defer stop()
	var err error
	for attempt := range 3 {
		var code providers.DeviceCode
		code, err = f.driver.StartDevice(ctx, f.client, f.request.Region)
		if err == nil {
			if code.ExpiresIn <= 0 || code.ExpiresIn > 86400 || code.Interval <= 0 || code.Interval > 3600 {
				return providers.DeviceCode{}, ErrOAuthUpstream
			}
			return code, nil
		}
		delay, retry := oauthRetry(err, 2*time.Second<<attempt)
		if !retry || attempt == 2 || !waitFor(ctx, delay) {
			break
		}
	}
	return providers.DeviceCode{}, err
}

func (m *OAuthManager) beginPollingLocked(f *oauthFlow, code providers.DeviceCode) {
	f.expires = time.Now().Add(time.Duration(code.ExpiresIn) * time.Second)
	f.view.Status, f.view.Message = "pending", ""
	f.view.ExpiresAt, f.view.IntervalSeconds = f.expires.Unix(), code.Interval
	f.view.VerificationURL, f.view.VerificationURLComplete = code.VerificationURL, code.VerificationURLComplete
	f.view.UserCode, f.view.Orgs = code.UserCode, nil
	f.credential = providers.Credentials{}
	expires := f.expires
	m.wg.Go(func() { m.poll(f, code, expires) })
}

func (m *OAuthManager) poll(f *oauthFlow, code providers.DeviceCode, expires time.Time) {
	ctx, cancel := context.WithDeadline(f.ctx, expires)
	defer cancel()
	interval := code.Interval
	delay := time.Duration(interval) * m.unit
	backoff := max(2*m.unit, delay*2)
	for waitFor(ctx, delay) {
		result, err := f.driver.PollDevice(ctx, f.client, code)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			pause, retry := oauthRetry(err, backoff)
			if !retry {
				m.finish(f, "failed", "供应商授权请求失败")
				return
			}
			delay = max(pause, time.Duration(interval)*m.unit)
			backoff = min(max(time.Minute, 2*time.Duration(interval)*m.unit), backoff*2)
			continue
		}
		switch result.Status {
		case providers.Authorized:
			m.authorized(ctx, f, result.Credential)
			return
		case providers.Denied:
			m.finish(f, "denied", "用户拒绝授权")
			return
		case providers.Expired:
			m.finish(f, "expired", "设备授权已过期")
			return
		case providers.SlowDown:
			interval += 5
			m.mu.Lock()
			if f.view.Status == "pending" {
				f.view.IntervalSeconds = interval
			}
			m.mu.Unlock()
		case providers.Pending:
		default:
			m.finish(f, "failed", "供应商授权状态无效")
			return
		}
		delay = time.Duration(interval) * m.unit
		backoff = delay * 2
	}
	if f.ctx.Err() == nil {
		m.finish(f, "expired", "设备授权已过期")
	}
}

func (m *OAuthManager) authorized(ctx context.Context, f *oauthFlow, credential providers.Credentials) {
	var orgs []providers.Org
	if f.orgDriver != nil {
		var err error
		orgs, err = f.orgDriver.ListOrgs(ctx, f.client, credential)
		if err != nil || len(orgs) == 0 {
			m.finish(f, "failed", "无法读取授权工作区")
			return
		}
		for i := range orgs {
			orgs[i].Name = safeOrgName(orgs[i].Name, credential)
		}
	}

	m.mu.Lock()
	if f.view.Status != "pending" || f.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	var selected providers.Org
	switch {
	case f.targetOrg.ID != "":
		selected = f.targetOrg
		if credential.OrgID != "" && credential.OrgID != selected.ID {
			m.finishLocked(f, "failed", "请在 OpenCode 授权页面选择指定工作区")
			m.mu.Unlock()
			return
		}
		for _, org := range orgs {
			if org.ID == selected.ID && org.Name != "" {
				selected.Name = org.Name
			}
		}
	case len(orgs) > 1:
		f.view.Status = "awaiting_org"
		f.view.Orgs, f.credential = orgs, credential
		clearDeviceCode(&f.view)
		m.mu.Unlock()
		return
	case len(orgs) == 1:
		selected = orgs[0]
	}
	f.view.Status = "saving"
	m.mu.Unlock()
	_ = m.bind(f, credential, selected)
}

func (m *OAuthManager) Get(id string) (OAuthView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.lookupLocked(id)
	if err != nil {
		return OAuthView{}, err
	}
	return cloneOAuthView(f.view), nil
}

func (m *OAuthManager) Cancel(id string) (OAuthView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := m.lookupLocked(id)
	if err != nil {
		return OAuthView{}, err
	}
	if f.view.Status == "cancelled" {
		return cloneOAuthView(f.view), nil
	}
	switch f.view.Status {
	case "starting", "pending", "awaiting_org":
		m.finishLocked(f, "cancelled", "")
		return cloneOAuthView(f.view), nil
	default:
		return OAuthView{}, ErrOAuthConflict
	}
}

func (m *OAuthManager) SelectOrg(ctx context.Context, id, orgID string) (OAuthView, error) {
	m.mu.Lock()
	f, err := m.lookupLocked(id)
	if err != nil {
		m.mu.Unlock()
		return OAuthView{}, err
	}
	if m.closed || f.view.Status != "awaiting_org" {
		m.mu.Unlock()
		return OAuthView{}, ErrOAuthConflict
	}
	var selected providers.Org
	for _, candidate := range f.view.Orgs {
		if candidate.ID == orgID {
			selected = candidate
			break
		}
	}
	if selected.ID == "" {
		m.mu.Unlock()
		return OAuthView{}, ErrOAuthInput
	}
	m.wg.Add(1)
	defer m.wg.Done()
	credential := f.credential
	// 工作区绑定的令牌只用于签发时选定的工作区。切换需要在供应商页面确认。
	if credential.OrgID == "" || credential.OrgID == selected.ID {
		f.view.Status = "saving"
		m.mu.Unlock()
		if err := m.bind(f, credential, selected); err != nil {
			return OAuthView{}, err
		}
		return m.Get(id)
	}
	f.view.Status = "starting"
	m.mu.Unlock()
	code, err := m.requestCode(ctx, f)
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.ctx.Err() != nil {
		return OAuthView{}, ErrOAuthConflict
	}
	if err != nil {
		f.view.Status = "awaiting_org"
		return OAuthView{}, ErrOAuthUpstream
	}
	f.targetOrg = selected
	m.beginPollingLocked(f, code)
	f.view.Message = "请在 OpenCode 授权页面选择指定工作区"
	return cloneOAuthView(f.view), nil
}

func (m *OAuthManager) bind(f *oauthFlow, credential providers.Credentials, org providers.Org) error {
	if org.ID != "" {
		credential.OrgID = org.ID
	}
	data, err := json.Marshal(credential)
	if err != nil {
		m.finish(f, "failed", "无法保存授权")
		return store.ErrStorage
	}
	defer clear(data)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(f.ctx), 20*time.Second)
	defer cancel()
	account := f.account
	err = m.refresh.WithAccount(ctx, account.ID, func() error {
		if f.request.AccountID != "" {
			current, err := m.repo.Account(ctx, account.ID)
			if err != nil {
				return err
			}
			account = current.Account
			applyOAuthOptions(&account, f.request)
		}
		account.AuthMode = providers.OAuthMode
		if org.ID != "" {
			if org.Name != "" || org.ID != account.OrgID {
				account.OrgName = org.Name
			}
			account.OrgID = org.ID
		}
		var err error
		if f.request.AccountID == "" {
			err = m.repo.CreateAccount(ctx, account, data)
		} else {
			err = m.repo.UpdateAccount(ctx, account, data)
		}
		if err == nil {
			m.refresh.ForgetPending(account.ID)
		}
		return err
	})
	if err != nil {
		m.finish(f, "failed", "无法保存授权")
		return err
	}
	_ = m.refresh.Rebuild(ctx)
	m.mu.Lock()
	f.view.AccountID = account.ID
	m.finishLocked(f, "authorized", "")
	m.mu.Unlock()
	_, _ = m.refresh.StartRefresh(RefreshTarget{AccountID: account.ID})
	return nil
}

func (m *OAuthManager) finish(f *oauthFlow, status, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finishLocked(f, status, message)
}

func (m *OAuthManager) finishLocked(f *oauthFlow, status, message string) {
	if !f.finished.IsZero() {
		return
	}
	f.view.Status, f.view.Message = status, message
	f.view.Orgs = nil
	clearDeviceCode(&f.view)
	f.credential = providers.Credentials{}
	f.finished = time.Now()
	f.cancel()
}

func clearDeviceCode(view *OAuthView) {
	view.UserCode, view.VerificationURL, view.VerificationURLComplete = "", "", ""
}

func cloneOAuthView(view OAuthView) OAuthView {
	view.Orgs = append([]providers.Org(nil), view.Orgs...)
	return view
}

func (m *OAuthManager) lookupLocked(id string) (*oauthFlow, error) {
	f := m.flows[id]
	if f == nil {
		return nil, store.ErrNotFound
	}
	if !f.expires.IsZero() && !f.expires.After(time.Now()) && f.view.Status == "awaiting_org" {
		m.finishLocked(f, "expired", "设备授权已过期")
	}
	return f, nil
}

func (m *OAuthManager) clean() {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case now := <-timer.C:
			m.mu.Lock()
			m.cleanLocked(now)
			m.mu.Unlock()
		}
	}
}

func (m *OAuthManager) cleanLocked(now time.Time) {
	for id, f := range m.flows {
		switch {
		case !f.finished.IsZero() && now.Sub(f.finished) >= 10*time.Minute:
			delete(m.flows, id)
		case f.view.Status == "awaiting_org" && !f.expires.After(now):
			m.finishLocked(f, "expired", "设备授权已过期")
		}
	}
}

func (m *OAuthManager) evictLocked() {
	var oldest string
	var when time.Time
	for id, f := range m.flows {
		if !f.finished.IsZero() && (oldest == "" || f.finished.Before(when)) {
			oldest, when = id, f.finished
		}
	}
	delete(m.flows, oldest)
}

func waitFor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func oauthRetry(err error, backoff time.Duration) (time.Duration, bool) {
	var failure *providers.Failure
	if !errors.As(err, &failure) {
		return 0, false
	}
	if failure.Kind == providers.Throttled {
		return max(30*time.Second, backoff, failure.RetryAfter), true
	}
	return backoff, failure.Kind == providers.Network || failure.HTTPStatus == 408 || (failure.HTTPStatus >= 500 && failure.HTTPStatus <= 599)
}

func safeOrgName(name string, c providers.Credentials) string {
	for _, secret := range []string{c.AccessToken, c.RefreshToken, c.IDToken} {
		if secret != "" && strings.Contains(name, secret) {
			return ""
		}
	}
	return bounded(strings.TrimSpace(name), 128)
}
