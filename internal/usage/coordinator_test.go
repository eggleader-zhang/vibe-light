package usage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hubcrypto "home-hub-cloud/internal/crypto"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"
)

type stubProvider struct {
	desc  providers.Descriptor
	fetch func(context.Context, providers.Credentials, providers.SaveCredential) (quota.Result, error)
}

func (s stubProvider) Descriptor() providers.Descriptor { return s.desc }

func (s stubProvider) Fetch(ctx context.Context, _ *http.Client, c providers.Credentials, save providers.SaveCredential) (quota.Result, error) {
	return s.fetch(ctx, c, save)
}

func newRepo(t *testing.T) *store.Store {
	t.Helper()
	key, _ := hubcrypto.New("synthetic-master")
	repo, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

func testCoordinator(t *testing.T, repo *store.Store, vendor providers.Provider, interval time.Duration) *Coordinator {
	t.Helper()
	c, err := NewCoordinator(t.Context(), repo, CoordinatorOptions{
		Providers:      map[string]providers.Provider{vendor.Descriptor().ID: vendor},
		Client:         func(_, _, _ string) (*http.Client, error) { return &http.Client{}, nil },
		PhaseHeartbeat: 8 * time.Millisecond, AutoInterval: interval,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func addAccount(t *testing.T, repo *store.Store, id, provider string, enabled bool, credentials providers.Credentials) {
	t.Helper()
	data, err := json.Marshal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	err = repo.CreateAccount(t.Context(), store.Account{ID: id, ProviderID: provider, DisplayName: "账号 " + id,
		AuthMode: providers.TokenMode, ProxyMode: "inherit", Enabled: enabled}, data)
	if err != nil {
		t.Fatal(err)
	}
}

func sampleResult() quota.Result {
	return quota.Result{Status: quota.OK, Windows: []quota.Window{{ID: "monthly", Label: "余额", Kind: "prepaid",
		Unit: "cents", Remaining: quota.Ptr(int64(100)), Status: quota.OK}}, Meta: quota.Metadata{Source: quota.OfficialAPI}}
}

func TestRecentRefreshPhase(t *testing.T) {
	var seconds atomic.Int64
	c, err := NewCoordinator(t.Context(), newRepo(t), CoordinatorOptions{
		Client: func(_, _, _ string) (*http.Client, error) { return &http.Client{}, nil },
		Now:    func() time.Time { return time.Unix(1792416000+seconds.Load(), 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if _, ok := c.RecentRefreshPhase(); ok {
		t.Fatal("未刷新时不应有缓存事件")
	}
	c.phase("first", "failed")
	seconds.Store(30)
	c.phase("second", "done")
	seconds.Store(90)
	event, ok := c.RecentRefreshPhase()
	if !ok || event.Name != "refresh_phase" || string(event.Data) != `{"requestId":"second","phase":"done"}` {
		t.Fatal("没有返回最近一条仍在有效期内的事件")
	}
	clear(event.Data)
	_, events, unsubscribe := c.SubscribeWithRefreshPhase()
	defer unsubscribe()
	c.phase("third", "waiting")
	if got := <-events; string(got.Data) != `{"requestId":"second","phase":"done"}` {
		t.Fatal("补发事件被调用者修改，或落在实时事件之后")
	}
	if got := <-events; string(got.Data) != `{"requestId":"third","phase":"waiting"}` {
		t.Fatal("补发后未收到实时事件")
	}
	seconds.Store(151)
	if _, ok := c.RecentRefreshPhase(); ok {
		t.Fatal("缓存事件超时后仍可读取")
	}
}

type joinContext struct {
	context.Context
	joined chan<- struct{}
}

func (c joinContext) Done() <-chan struct{} {
	c.joined <- struct{}{}
	return c.Context.Done()
}

func TestAccountSingleflightAndCachePreservation(t *testing.T) {
	repo := newRepo(t)
	addAccount(t, repo, "first", providers.DeepSeek, true, providers.Credentials{Token: "synthetic-account-one"})
	addAccount(t, repo, "second", providers.DeepSeek, true, providers.Credentials{Token: "synthetic-account-two"})
	var attempts, account2 atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	driver := stubProvider{desc: providers.Descriptor{ID: providers.DeepSeek}, fetch: func(ctx context.Context, c providers.Credentials, _ providers.SaveCredential) (quota.Result, error) {
		if c.Token == "synthetic-account-two" {
			account2.Add(1)
			return sampleResult(), nil
		}
		if attempts.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return quota.Result{}, ctx.Err()
			}
			return sampleResult(), nil
		}
		return quota.Result{}, errors.New("synthetic-account-one echoed by upstream")
	}}
	c := testCoordinator(t, repo, driver, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	const parallel = 25
	result := make(chan outcome, parallel+1)
	var wg sync.WaitGroup
	wg.Go(func() { result <- c.refreshAccount(ctx, "first", false) })
	waitChannel(t, ctx, entered)
	joined := make(chan struct{}, 2*parallel)
	for range parallel {
		wg.Go(func() { result <- c.refreshAccount(joinContext{ctx, joined}, "first", false) })
	}
	for range parallel {
		waitChannel(t, ctx, joined)
	}
	close(release)
	wg.Wait()
	close(result)
	for value := range result {
		if value != succeeded {
			t.Fatal("共享刷新结果出错")
		}
	}
	initial, err := repo.Account(ctx, "first")
	if err != nil || attempts.Load() != 1 || len(initial.State.Windows) != 1 {
		t.Fatal("并发刷新没有合并")
	}
	_, events, unsubscribe := c.Subscribe()
	defer unsubscribe()
	id, err := c.StartRefresh(RefreshTarget{ProviderID: providers.DeepSeek})
	if err != nil {
		t.Fatal(err)
	}
	waitPhase(t, ctx, events, id, "partial")
	faulted, err := repo.Account(ctx, "first")
	if err != nil || faulted.State.Status != quota.Stale || faulted.State.LastSuccessAt != initial.State.LastSuccessAt ||
		len(faulted.State.Windows) != 1 || faulted.State.LastError != "暂时无法刷新供应商额度" || account2.Load() != 1 {
		t.Fatal("部分失败影响了其他账号、旧窗口或真实刷新时间")
	}
}

func TestAutomaticSettingsTakeEffect(t *testing.T) {
	repo := newRepo(t)
	addAccount(t, repo, "auto", providers.DeepSeek, true, providers.Credentials{Token: "synthetic-auto"})
	if err := repo.PutSettings(t.Context(), map[string]string{store.AutoRefreshEnabled: "false"}); err != nil {
		t.Fatal(err)
	}
	calls := make(chan struct{}, 10)
	driver := stubProvider{desc: providers.Descriptor{ID: providers.DeepSeek}, fetch: func(context.Context, providers.Credentials, providers.SaveCredential) (quota.Result, error) {
		select {
		case calls <- struct{}{}:
		default:
		}
		return sampleResult(), nil
	}}
	c := testCoordinator(t, repo, driver, 15*time.Millisecond)
	select {
	case <-calls:
		t.Fatal("关闭自动刷新仍向上游发出请求")
	case <-time.After(45 * time.Millisecond):
	}
	if err := repo.PutSettings(t.Context(), map[string]string{store.AutoRefreshEnabled: "true", store.GlobalProxy: "http://example.test"}); err != nil {
		t.Fatal(err)
	}
	c.SettingsChanged()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	waitChannel(t, ctx, calls)
	if err := repo.PutSettings(t.Context(), map[string]string{store.AutoRefreshMinutes: "2", store.GlobalProxy: ""}); err != nil {
		t.Fatal(err)
	}
	c.SettingsChanged()
	settings, err := c.Settings(ctx)
	if err != nil || settings.AutoRefreshMinutes != 2 || settings.GlobalProxyURL != "" {
		t.Fatal("设置更新没有立即生效")
	}
	select {
	case <-calls:
		t.Fatal("旧定时周期未停止")
	case <-time.After(50 * time.Millisecond):
	}
}

func waitChannel(t *testing.T, ctx context.Context, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatal("等待后台任务超时")
	case <-ch:
	}
}

func waitPhase(t *testing.T, ctx context.Context, events <-chan Event, id, phase string) {
	t.Helper()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("没有收到 %s 刷新阶段", phase)
		case event, ok := <-events:
			if !ok {
				t.Fatal("刷新事件流已关闭")
			}
			if event.Name == "refresh_phase" {
				var data struct{ RequestID, Phase string }
				if json.Unmarshal(event.Data, &data) == nil && data.RequestID == id && data.Phase == phase {
					return
				}
			}
		}
	}
}
