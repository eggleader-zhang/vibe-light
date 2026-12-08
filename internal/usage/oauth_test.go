package usage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"
)

type deviceStub struct {
	stubProvider
	start func() providers.DeviceCode
	poll  func(providers.DeviceCode) providers.PollResult
}

func (s deviceStub) StartDevice(context.Context, *http.Client, string) (providers.DeviceCode, error) {
	return s.start(), nil
}

func (s deviceStub) PollDevice(_ context.Context, _ *http.Client, code providers.DeviceCode) (providers.PollResult, error) {
	return s.poll(code), nil
}

type orgStub struct{ deviceStub }

func (orgStub) ListOrgs(context.Context, *http.Client, providers.Credentials) ([]providers.Org, error) {
	return []providers.Org{{ID: "wrk_first", Name: "第一工作区"}, {ID: "wrk_second", Name: "第二工作区"}}, nil
}

func TestOAuthSelectionRotationCancelAndReauthorize(t *testing.T) {
	repo := newRepo(t)
	var starts, polls, refreshes atomic.Int32
	queried := make(chan struct{}, 5)
	driver := orgStub{deviceStub{
		stubProvider: stubProvider{
			desc: providers.Descriptor{ID: providers.OpenCode, Name: "OpenCode Go", DefaultMode: providers.OAuthMode},
			fetch: func(_ context.Context, c providers.Credentials, _ providers.SaveCredential) (quota.Result, error) {
				if c.OrgID != "wrk_second" {
					t.Error("OAuth 首刷没有使用选定工作区")
				}
				refreshes.Add(1)
				queried <- struct{}{}
				return sampleResult(), nil
			},
		},
		start: func() providers.DeviceCode {
			id := "initial"
			switch starts.Add(1) {
			case 2, 3:
				id = "second"
			case 4:
				id = "cancel"
			}
			return providers.DeviceCode{Code: id, UserCode: "USER-01", Interval: 1, ExpiresIn: 60,
				VerificationURL: "https://opencode.ai/console/device"}
		},
		poll: func(code providers.DeviceCode) providers.PollResult {
			switch code.Code {
			case "initial":
				switch polls.Add(1) {
				case 1:
					return providers.PollResult{Status: providers.Pending}
				case 2:
					return providers.PollResult{Status: providers.SlowDown}
				}
				return providers.PollResult{Status: providers.Authorized, Credential: providers.Credentials{
					AccessToken: "first-access", RefreshToken: "first-refresh", OrgID: "wrk_first",
				}}
			case "second":
				return providers.PollResult{Status: providers.Authorized, Credential: providers.Credentials{
					AccessToken: "second-access", RefreshToken: "second-refresh", OrgID: "wrk_second",
				}}
			default:
				return providers.PollResult{Status: providers.Pending}
			}
		},
	}}
	c := testCoordinator(t, repo, driver, 0)
	m := NewOAuthManager(t.Context(), repo, c, 8*time.Millisecond)
	t.Cleanup(m.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started, err := m.StartOAuth(ctx, OAuthStart{ProviderID: providers.OpenCode})
	if err != nil || started.Status != "pending" || started.UserCode == "" || started.IntervalSeconds != 1 {
		t.Fatalf("启动设备码会话失败 %v", err)
	}
	waitOAuth(t, ctx, m, started.FlowID, func(v OAuthView) bool { return v.IntervalSeconds == 6 })
	waiting := waitOAuth(t, ctx, m, started.FlowID, func(v OAuthView) bool { return v.Status == "awaiting_org" })
	if len(waiting.Orgs) != 2 || waiting.UserCode != "" {
		t.Fatal("等待工作区选择时公开状态不正确")
	}
	if rows, err := repo.Accounts(ctx); err != nil || len(rows) != 0 {
		t.Fatal("用户选工作区前凭据或账号提前保存")
	}
	if _, err := m.SelectOrg(ctx, started.FlowID, "wrk_missing"); !errors.Is(err, ErrOAuthInput) {
		t.Fatal("未授权的工作区应被拒绝")
	}
	view, err := m.SelectOrg(ctx, started.FlowID, "wrk_second")
	if err != nil || view.Status != "pending" || view.UserCode == "" {
		t.Fatalf("切换 OAuth 绑定范围没有发起新的设备授权 %v", err)
	}
	complete := waitOAuth(t, ctx, m, started.FlowID, func(v OAuthView) bool { return v.Status == "authorized" })
	waitChannel(t, ctx, queried)
	assertOAuthAccount(t, ctx, repo, complete.AccountID)
	again, err := m.StartOAuth(ctx, OAuthStart{AccountID: complete.AccountID})
	if err != nil {
		t.Fatal(err)
	}
	waitOAuth(t, ctx, m, again.FlowID, func(v OAuthView) bool { return v.Status == "awaiting_org" })
	bound, err := m.SelectOrg(ctx, again.FlowID, "wrk_second")
	if err != nil || bound.AccountID != complete.AccountID || bound.Status != "authorized" {
		t.Fatalf("同工作区重新授权没有更新现有账号 %v", err)
	}
	waitChannel(t, ctx, queried)
	assertOAuthAccount(t, ctx, repo, bound.AccountID)
	pending, err := m.StartOAuth(ctx, OAuthStart{ProviderID: providers.OpenCode})
	if err != nil {
		t.Fatal(err)
	}
	cancelling, err := m.Cancel(pending.FlowID)
	if err != nil || cancelling.Status != "cancelled" || cancelling.UserCode != "" {
		t.Fatal("取消设备授权失败")
	}
	if _, err := m.Cancel(pending.FlowID); err != nil {
		t.Fatal("取消操作应幂等")
	}
	if got := refreshes.Load(); got != 2 {
		t.Fatalf("首次刷新次数不正确 %d", got)
	}
}

func TestOAuthTerminalStates(t *testing.T) {
	for status, want := range map[providers.PollStatus]string{providers.Expired: "expired", providers.Denied: "denied", providers.Authorized: "authorized"} {
		t.Run(want, func(t *testing.T) {
			repo := newRepo(t)
			driver := deviceStub{
				stubProvider: stubProvider{desc: providers.Descriptor{ID: providers.Kimi, Name: "Kimi", DefaultMode: providers.OAuthMode},
					fetch: func(context.Context, providers.Credentials, providers.SaveCredential) (quota.Result, error) {
						return sampleResult(), nil
					}},
				start: func() providers.DeviceCode {
					return providers.DeviceCode{Code: "test-device", UserCode: "CODE", Interval: 1, ExpiresIn: 60, VerificationURL: "https://auth.kimi.com"}
				},
				poll: func(providers.DeviceCode) providers.PollResult {
					return providers.PollResult{Status: status, Credential: providers.Credentials{AccessToken: "test-access", RefreshToken: "test-refresh"}}
				},
			}
			c := testCoordinator(t, repo, driver, 0)
			m := NewOAuthManager(t.Context(), repo, c, time.Millisecond)
			t.Cleanup(m.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			start, err := m.StartOAuth(ctx, OAuthStart{ProviderID: providers.Kimi})
			if err != nil {
				t.Fatal(err)
			}
			view := waitOAuth(t, ctx, m, start.FlowID, func(v OAuthView) bool { return v.Status == want })
			rows, err := repo.Accounts(ctx)
			if err != nil || (want == "authorized" && (len(rows) != 1 || !rows[0].HasCredential || view.AccountID == "")) ||
				(want != "authorized" && len(rows) != 0) {
				t.Fatal("设备授权结束后的账号状态不正确")
			}
		})
	}
}

func assertOAuthAccount(t *testing.T, ctx context.Context, repo *store.Store, id string) {
	t.Helper()
	record, err := repo.Account(ctx, id)
	if err != nil || record.OrgID != "wrk_second" || record.OrgName != "第二工作区" || !record.HasCredential ||
		record.AuthMode != providers.OAuthMode {
		t.Fatal("OpenCode 工作区和凭据未一起提交")
	}
	raw, err := repo.Credential(ctx, id)
	var credential providers.Credentials
	if err != nil || json.Unmarshal(raw, &credential) != nil || credential.RefreshToken != "second-refresh" || credential.OrgID != record.OrgID {
		t.Fatal("OpenCode 绑定保存的凭据错误")
	}
}

func waitOAuth(t *testing.T, ctx context.Context, m *OAuthManager, id string, condition func(OAuthView) bool) OAuthView {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		view, err := m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if condition(view) {
			return view
		}
		select {
		case <-ctx.Done():
			t.Fatalf("等待授权状态超时，当前状态 %s", view.Status)
		case <-ticker.C:
		}
	}
}
