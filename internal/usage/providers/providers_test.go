package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	hubcrypto "home-hub-cloud/internal/crypto"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/testhttp"
	"home-hub-cloud/internal/usage/quota"
)

var clock = time.Unix(1_792_416_000, 0)

func mockProvider(t *testing.T, id string, handler http.HandlerFunc) (Provider, *http.Client) {
	t.Helper()
	base, client := testhttp.Start(t, handler)
	o := Options{
		Now: func() time.Time { return clock }, KimiDeviceID: "synthetic-device",
		Endpoints: map[string]Endpoints{id: {UsageBase: base, AuthBase: base, GlobalUsageBase: base, GlobalAuthBase: base}},
	}
	return New(o)[id], client
}

func fixture(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func testJWT(claims string) string {
	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".signature"
}

func formIs(t *testing.T, r *http.Request, key, want string) {
	t.Helper()
	if err := r.ParseForm(); err != nil || r.Method != http.MethodPost ||
		r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Form.Get(key) != want {
		t.Errorf("上游表单字段 %s 不符合契约", key)
	}
}

func headerIs(t *testing.T, r *http.Request, key, want string) {
	t.Helper()
	if r.Header.Get(key) != want {
		t.Errorf("上游请求头 %s 不符合契约", key)
	}
}

func wantWindow(t *testing.T, rows []quota.Window, id string) quota.Window {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("缺少窗口 %s", id)
	return quota.Window{}
}

func equalPtr[T comparable](value *T, want T) bool { return value != nil && *value == want }

func TestCodexDeviceRefreshAndAdditionalLimits(t *testing.T) {
	idToken := testJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"upstream-account","chatgpt_plan_type":"plus"}}`)
	access := testJWT(fmt.Sprintf(`{"exp":%d}`, clock.Unix()+3600))
	var polls, queries atomic.Int32
	var saved atomic.Bool
	p, client := mockProvider(t, Codex, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			var fields map[string]string
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&fields) != nil || fields["client_id"] != codexClientID {
				t.Error("Codex 设备码请求无效")
			}
			_, _ = io.WriteString(w, `{"device_auth_id":"synthetic-device-id","usercode":"ABCD-1234","interval":"2"}`)
		case "/api/accounts/deviceauth/token":
			var fields map[string]string
			if json.NewDecoder(r.Body).Decode(&fields) != nil || fields["user_code"] != "ABCD-1234" || fields["device_auth_id"] != "synthetic-device-id" {
				t.Error("Codex 轮询请求无效")
			}
			if polls.Add(1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"authorization_code":"one-time-code","code_verifier":"synthetic-verifier"}`)
		case "/oauth/token":
			if strings.Contains(r.Header.Get("Content-Type"), "json") {
				var fields map[string]string
				if json.NewDecoder(r.Body).Decode(&fields) != nil || fields["grant_type"] != "refresh_token" || fields["refresh_token"] != "old-refresh" {
					t.Error("Codex 换发 JSON 不正确")
				}
				_, _ = io.WriteString(w, `{"access_token":"rotated-access","refresh_token":"rotated-refresh"}`)
				return
			}
			formIs(t, r, "grant_type", "authorization_code")
			formIs(t, r, "code_verifier", "synthetic-verifier")
			if !strings.HasSuffix(r.Form.Get("redirect_uri"), "/deviceauth/callback") {
				t.Error("Codex PKCE 回调地址错误")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": access, "refresh_token": "old-refresh", "id_token": idToken})
		case "/backend-api/wham/usage":
			headerIs(t, r, "ChatGPT-Account-Id", "upstream-account")
			if queries.Add(1) == 1 {
				headerIs(t, r, "Authorization", "Bearer "+access)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			headerIs(t, r, "Authorization", "Bearer rotated-access")
			if !saved.Load() {
				t.Error("Codex 重试早于凭据保存")
			}
			_, _ = io.WriteString(w, `{"plan_type":"pro_5x","rate_limit":{},"additional_rate_limits":[{"metered_feature":"model-gpt","limit_name":"GPT","rate_limit":{"primary_window":{"used_percent":12.555,"limit_window_seconds":604800,"reset_at":1793000000}}}],"credits":{"balance":"0.125","has_credits":true},"rate_limit_reset_credits":{"available_count":4}}`)
		default:
			t.Errorf("Codex 意外路由 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	driver := p.(DeviceProvider)
	d, err := driver.StartDevice(t.Context(), client, "")
	if err != nil || d.Interval != 2 || d.ExpiresIn != 900 || !strings.HasSuffix(d.VerificationURL, "/codex/device") {
		t.Fatalf("Codex 设备码响应错误 %v", err)
	}
	pending, err := driver.PollDevice(t.Context(), client, d)
	if err != nil || pending.Status != Pending {
		t.Fatal("Codex 等待授权状态错误")
	}
	result, err := driver.PollDevice(t.Context(), client, d)
	if err != nil || result.Status != Authorized || result.Credential.AccountID != "upstream-account" {
		t.Fatalf("Codex 授权交换错误 %v", err)
	}
	got, err := p.Fetch(t.Context(), client, result.Credential, func(value Credentials) error {
		if value.RefreshToken != "rotated-refresh" || value.AccountID != "upstream-account" {
			t.Error("Codex 合并换发凭据错误")
		}
		saved.Store(true)
		return nil
	})
	if err != nil || got.Meta.PlanName != "ChatGPT Pro5X" || len(got.Windows) != 3 || got.Windows[0].PoolID != "model-gpt" ||
		!equalPtr(got.Windows[0].Percent, int64(8744)) || !equalPtr(got.Windows[0].ResetAt, int64(1793000000)) ||
		got.Windows[1].DisplayAmount != "0.125" || queries.Load() != 2 {
		t.Fatalf("Codex 附加限额、积分或套餐转换错误 %v", err)
	}
	source, err := decodeObject(fixture(t, "openai-codex-client-shape.json"))
	if err != nil {
		t.Fatal(err)
	}
	windows, err := codexWindows(source)
	if err != nil || len(windows) != 2 || windows[0].ID != "rolling_5h" || windows[1].ID != "weekly" {
		t.Fatal("Codex 未按实际时长映射窗口")
	}
}

func TestKimiOAuthAndManualContracts(t *testing.T) {
	var refreshed atomic.Bool
	legacy := fixture(t, "kimi-coding-plan-shape.json")
	p, client := mockProvider(t, Kimi, func(w http.ResponseWriter, r *http.Request) {
		headerIs(t, r, "X-Msh-Platform", "ai_usage_companion_android")
		headerIs(t, r, "X-Msh-Device-Id", "synthetic-device")
		for _, key := range []string{"X-Msh-Version", "X-Msh-Device-Name", "X-Msh-Device-Model", "X-Msh-Os-Version", "User-Agent"} {
			if r.Header.Get(key) == "" {
				t.Errorf("Kimi 缺少请求头 %s", key)
			}
		}
		switch r.URL.Path {
		case "/api/oauth/device_authorization":
			formIs(t, r, "client_id", kimiClientID)
			_, _ = io.WriteString(w, `{"device_code":"device-id","user_code":"CODE","verification_uri":"https://auth.kimi.ai/dev","verification_uri_complete":"https://auth.kimi.ai/dev?code=CODE","expires_in":600,"interval":2}`)
		case "/api/oauth/token":
			formIs(t, r, "client_id", kimiClientID)
			switch r.Form.Get("grant_type") {
			case deviceGrant:
				formIs(t, r, "device_code", "device-id")
				_, _ = io.WriteString(w, `{"access_token":"old-access","refresh_token":"old-refresh","expires_in":59}`)
			case "refresh_token":
				formIs(t, r, "refresh_token", "old-refresh")
				_, _ = io.WriteString(w, `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`)
			default:
				t.Error("Kimi grant_type 意外")
			}
		case "/usages":
			if r.Header.Get("Authorization") == "Bearer manual-kimi" {
				_, _ = w.Write(legacy)
				return
			}
			headerIs(t, r, "Authorization", "Bearer new-access")
			if !refreshed.Load() {
				t.Error("Kimi 查询早于换发凭据保存")
			}
			_, _ = io.WriteString(w, `{"user":{"membership":{"level":"LEVEL_INTERMEDIATE"}},"limits":[{"window":{"duration":5,"timeUnit":"TIME_UNIT_HOUR"},"detail":{"limit":"125","remaining":"45","reset_at":1792418000}}],"usages":{"limit_7d":{"used_ratio":"0.09","reset_time":"2026-10-22T01:00:00Z"},"limit_month_code":{"usedRatio":"1"}},"boosterWallet":{"balance":{"type":"BOOSTER","amountLeft":"123456789"},"monthlyChargeLimit":{"priceInCents":1234,"currency":"USD"},"monthlyUsed":{"priceInCents":101},"monthlyChargeLimitEnabled":true}}`)
		case "/me":
			w.WriteHeader(http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	})
	driver := p.(DeviceProvider)
	d, err := driver.StartDevice(t.Context(), client, Global)
	if err != nil || d.Region != Global || d.VerificationURLComplete != "https://auth.kimi.ai/dev?code=CODE" {
		t.Fatalf("Kimi 地区或验证链接错误 %v", err)
	}
	poll, err := driver.PollDevice(t.Context(), client, d)
	if err != nil || poll.Status != Authorized {
		t.Fatalf("Kimi 设备码轮询失败 %v", err)
	}
	got, err := p.Fetch(t.Context(), client, poll.Credential, func(saved Credentials) error {
		if saved.Region != Global || saved.RefreshToken != "new-refresh" {
			t.Error("Kimi 持久化换发凭据错误")
		}
		refreshed.Store(true)
		return nil
	})
	if err != nil || got.Meta.PlanName != "Kimi · Allegretto" || got.Status != quota.RateLimited ||
		!equalPtr(wantWindow(t, got.Windows, "rolling_5h").Percent, int64(3600)) ||
		!equalPtr(wantWindow(t, got.Windows, "weekly").Percent, int64(9100)) ||
		wantWindow(t, got.Windows, "extra_balance").DisplayAmount != "1.23456789 USD" ||
		!equalPtr(wantWindow(t, got.Windows, "extra_spending_cap").Remaining, int64(1133)) {
		t.Fatalf("Kimi 套餐、剩余量推算或加油包映射错误 %v", err)
	}
	got, err = p.Fetch(t.Context(), client, Credentials{Token: "manual-kimi"}, nil)
	if err != nil || len(got.Windows) != 2 || !equalPtr(got.Windows[0].Percent, int64(7900)) ||
		!equalPtr(got.Windows[1].Percent, int64(3600)) {
		t.Fatal("Kimi 手动 Token 无法读取旧接口样例")
	}
}

func TestOpenCodeWorkspaceRotationAndLegacy(t *testing.T) {
	replacement := Credentials{AccessToken: "opencode-new-access", RefreshToken: "opencode-new-refresh", OrgID: "wrk_workspace"}
	key, _ := hubcrypto.New("synthetic-master")
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.CreateAccount(t.Context(), store.Account{ID: "open", ProviderID: OpenCode, AuthMode: OAuthMode, Enabled: true, ProxyMode: "direct"}, nil); err != nil {
		t.Fatal(err)
	}
	console := fixture(t, "opencode-go-console-shape.json")
	legacy := fixture(t, "opencode-go-shape.json")
	var refreshes, usages atomic.Int32
	p, client := mockProvider(t, OpenCode, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/console/auth/device/code":
			formIs(t, r, "client_id", openCodeClientID)
			formIs(t, r, "supports_org_scope", "true")
			_, _ = io.WriteString(w, `{"device_code":"wrk-device","user_code":"ORG-1","verification_uri_complete":"/console/device?code=ORG-1","expires_in":600,"interval":5}`)
		case "/console/auth/device/token":
			formIs(t, r, "client_id", openCodeClientID)
			if r.Form.Get("grant_type") == deviceGrant {
				formIs(t, r, "device_code", "wrk-device")
				_, _ = io.WriteString(w, `{"access_token":"opencode-old-access","refresh_token":"opencode-old-refresh","expires_in":3600,"org_id":"wrk_workspace"}`)
			} else {
				formIs(t, r, "refresh_token", "opencode-old-refresh")
				refreshes.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": replacement.AccessToken, "refresh_token": replacement.RefreshToken, "expires_in": 3600,
				})
			}
		case "/console/api/orgs":
			headerIs(t, r, "Authorization", "Bearer opencode-old-access")
			_, _ = io.WriteString(w, `[{"id":"wrk_workspace","name":"工作区"}]`)
		case "/console/api/go/status":
			headerIs(t, r, "X-Org-Id", "wrk_workspace")
			if usages.Add(1) == 1 {
				headerIs(t, r, "Authorization", "Bearer opencode-old-access")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			headerIs(t, r, "Authorization", "Bearer "+replacement.AccessToken)
			var saved Credentials
			bytes, err := db.Credential(r.Context(), "open")
			if err != nil || json.Unmarshal(bytes, &saved) != nil || saved.RefreshToken != replacement.RefreshToken {
				t.Error("OpenCode 用量重试前没有事务保存单次有效凭据")
			}
			_, _ = w.Write(console)
		case "/zen/go/v1/usage":
			headerIs(t, r, "Authorization", "Bearer legacy-opencode")
			_, _ = w.Write(legacy)
		default:
			http.NotFound(w, r)
		}
	})
	d, err := p.(DeviceProvider).StartDevice(t.Context(), client, "")
	if err != nil || !strings.HasSuffix(d.VerificationURLComplete, "/console/device?code=ORG-1") {
		t.Fatalf("OpenCode 设备授权失败 %v", err)
	}
	poll, err := p.(DeviceProvider).PollDevice(t.Context(), client, d)
	if err != nil || poll.Status != Authorized {
		t.Fatalf("OpenCode 设备令牌无效 %v", err)
	}
	orgs, err := p.(OrgProvider).ListOrgs(t.Context(), client, poll.Credential)
	if err != nil || len(orgs) != 1 || orgs[0].Name != "工作区" {
		t.Fatalf("OpenCode 工作区读取失败 %v", err)
	}
	result, err := p.Fetch(t.Context(), client, poll.Credential, func(fresh Credentials) error {
		data, err := json.Marshal(fresh)
		if err != nil {
			return err
		}
		return db.PutCredential(context.Background(), "open", data)
	})
	if err != nil || result.Meta.PlanName != "OpenCode Go Plus" || refreshes.Load() != 1 ||
		!equalPtr(wantWindow(t, result.Windows, "weekly").Percent, int64(7500)) ||
		wantWindow(t, result.Windows, "rolling_5h").ResetAt != nil {
		t.Fatalf("OpenCode 控制台窗口或单次换发错误 %v", err)
	}
	result, err = p.Fetch(t.Context(), client, Credentials{Token: "legacy-opencode"}, nil)
	if err != nil || result.Status != quota.RateLimited || result.Meta.Source != quota.OfficialAPI ||
		!equalPtr(wantWindow(t, result.Windows, "monthly").Percent, int64(7500)) {
		t.Fatalf("OpenCode 旧接口不兼容 %v", err)
	}
	source, _ := decodeObject([]byte(`{"access":{"meters":{"week":{"usedMicroCents":"9007199254740992","limitMicroCents":"9007199254740993"}}}}`))
	windows, err := openCodeWindows(source)
	if err != nil || windows[0].Status != quota.OK || !equalPtr(windows[0].Percent, int64(0)) {
		t.Fatal("超过浮点安全整数范围的金额失去精度")
	}
}

func TestGrokOAuthBillingFallbackAndTypedErrors(t *testing.T) {
	var refreshed atomic.Bool
	var desiredStatus atomic.Int32
	desiredStatus.Store(http.StatusBadGateway)
	p, client := mockProvider(t, Grok, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/device/code":
			formIs(t, r, "scope", grokScope)
			_, _ = io.WriteString(w, `{"device_code":"grok-code","user_code":"GROK-123","verification_uri":"https://auth.x.ai/device","expires_in":480}`)
		case "/oauth2/token":
			formIs(t, r, "client_id", grokClientID)
			if r.Form.Get("grant_type") == deviceGrant {
				formIs(t, r, "device_code", "grok-code")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "old-grok-access", "refresh_token": "old-grok-refresh",
					"id_token": testJWT(`{"sub":"grok-account","tier":"grok"}`), "expires_in": 200,
				})
			} else {
				formIs(t, r, "refresh_token", "old-grok-refresh")
				_, _ = io.WriteString(w, `{"access_token":"new-grok-access","refresh_token":"new-grok-refresh","expires_in":7200}`)
			}
		case "/v1/user":
			headerIs(t, r, "X-XAI-Token-Auth", "xai-grok-cli")
			headerIs(t, r, "Authorization", "Bearer new-grok-access")
			if r.URL.Query().Get("include") != "subscription" || !refreshed.Load() {
				t.Error("Grok 用户请求不正确或换发尚未提交")
			}
			_, _ = io.WriteString(w, `{"subscription_tier_display":"SuperGrok Heavy"}`)
		case "/v1/settings":
			w.WriteHeader(http.StatusNotFound)
		case "/v1/billing":
			if r.URL.Query().Get("format") != "credits" {
				t.Error("Grok 账单路径不正确")
			}
			w.WriteHeader(int(desiredStatus.Load()))
			_, _ = io.WriteString(w, `{"error":{"message":"new-grok-access"}}`)
		case "/v1/rpc.Billing/GetUserBillingCredits":
			if r.Method != http.MethodPost {
				t.Error("Grok 账单回退请求方法不正确")
			}
			_, _ = io.WriteString(w, `{"config":{"isUnifiedBillingUser":true,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2026-06-01T00:00:00Z","end":"2026-06-08T00:00:00Z"},"onDemandCap":{"val":"9007199254740997"},"onDemandUsed":{"val":"9007199254740993"},"prepaidBalance":{"val":1250}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	d, err := p.(DeviceProvider).StartDevice(t.Context(), client, "")
	if err != nil || d.Interval != 5 || d.ExpiresIn != 480 {
		t.Fatalf("Grok 设备码错误 %v", err)
	}
	login, err := p.(DeviceProvider).PollDevice(t.Context(), client, d)
	if err != nil || login.Status != Authorized {
		t.Fatalf("Grok 授权失败 %v", err)
	}
	var current Credentials
	got, err := p.Fetch(t.Context(), client, login.Credential, func(fresh Credentials) error {
		current = fresh
		refreshed.Store(true)
		return nil
	})
	if err != nil || got.Meta.PlanName != "SuperGrok Heavy" || !equalPtr(wantWindow(t, got.Windows, "weekly").Percent, int64(10000)) ||
		!equalPtr(wantWindow(t, got.Windows, "additional_usage_cap").Remaining, int64(4)) ||
		wantWindow(t, got.Windows, "prepaid_balance").DisplayAmount != "12.5 USD" {
		t.Fatalf("Grok Unified Billing 或套餐映射错误 %v", err)
	}
	for status, kind := range map[int]FailureKind{402: Entitlement, 426: Upgrade} {
		desiredStatus.Store(int32(status))
		_, err := p.Fetch(t.Context(), client, current, nil)
		if !IsFailure(err, kind) || strings.Contains(err.Error(), current.AccessToken) {
			t.Fatalf("Grok HTTP %d 分类或安全错误信息不正确", status)
		}
	}
}

func TestOllamaBalanceAndOldWindows(t *testing.T) {
	p, client := mockProvider(t, Ollama, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/balance":
			if r.Method != http.MethodGet {
				t.Error("Ollama 余额请求方法不正确")
			}
			if r.Header.Get("Authorization") == "Bearer legacy-ollama" {
				_, _ = io.WriteString(w, `{"included":{"session":{"remaining_percent":"40.125","resets_at":1792419600},"weekly":{"remaining_percent":0}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"plan":"Pro","included":{"balance_usd":"0.0001","allowance_usd":12,"period":{"from":"2026-10-01T00:00:00Z","until":"2026-11-01T00:00:00Z"}},"purchased":{"balance_usd":"42.12"}}`)
		case "/api/me":
			if r.Method != http.MethodPost {
				t.Error("Ollama 套餐请求方法不正确")
			}
			if r.Header.Get("Authorization") == "Bearer legacy-ollama" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, `{"user":{"planType":"max"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	got, err := p.Fetch(t.Context(), client, Credentials{Token: "ollama-test"}, nil)
	if err != nil || got.Meta.PlanName != "Ollama / Max" ||
		wantWindow(t, got.Windows, "monthly").DisplayAmount != "0.0001 USD" ||
		!equalPtr(wantWindow(t, got.Windows, "purchased_balance").Remaining, int64(4212)) {
		t.Fatalf("Ollama 套餐、余额或金额错误 %v", err)
	}
	got, err = p.Fetch(t.Context(), client, Credentials{Token: "legacy-ollama"}, nil)
	if err != nil || got.Meta.PlanName != "Ollama / Pro" ||
		!equalPtr(wantWindow(t, got.Windows, "session").Percent, int64(4013)) ||
		wantWindow(t, got.Windows, "weekly").Status != quota.RateLimited {
		t.Fatalf("Ollama 旧窗口或默认套餐不正确 %v", err)
	}
}

func TestDeepSeekExactBalancesAndConditionalResponse(t *testing.T) {
	var calls atomic.Int32
	p, client := mockProvider(t, DeepSeek, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/balance" || r.Method != http.MethodGet {
			t.Error("DeepSeek 请求路径错误")
		}
		if r.Header.Get("Authorization") == "Bearer blocked-deepseek" {
			_, _ = io.WriteString(w, `{"is_available":false,"balance_infos":[{"currency":"USD","total_balance":"0.0001"}]}`)
			return
		}
		headerIs(t, r, "Authorization", "Bearer deepseek-test")
		if calls.Add(1) == 2 {
			headerIs(t, r, "If-None-Match", `"balance-1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"balance-1"`)
		_, _ = io.WriteString(w, `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"90071992547409.925","granted_balance":"0.01"},{"currency":"CNY","total_balance":"0","topped_up_balance":"0"}]}`)
	})
	value := int64(9007199254740993)
	for range 2 {
		got, err := p.Fetch(t.Context(), client, Credentials{Token: "deepseek-test"}, nil)
		if err != nil || got.Status != quota.OK || len(got.Windows) != 2 ||
			!equalPtr(wantWindow(t, got.Windows, "usd").Remaining, value) ||
			wantWindow(t, got.Windows, "usd").DisplayAmount != "90071992547409.925 USD" ||
			wantWindow(t, got.Windows, "usd").Percent != nil || wantWindow(t, got.Windows, "cny").Status != quota.RateLimited {
			t.Fatalf("DeepSeek 多币种余额或缓存错误，期望分值 %s，错误 %v", strconv.FormatInt(value, 10), err)
		}
	}
	got, err := p.Fetch(t.Context(), client, Credentials{Token: "blocked-deepseek"}, nil)
	if err != nil || got.Status != quota.RateLimited || wantWindow(t, got.Windows, "usd").Status != quota.OK {
		t.Fatal("DeepSeek 服务端可用标记或精确小数状态错误")
	}
}
