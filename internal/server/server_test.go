package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"home-hub-cloud/internal/config"
	"home-hub-cloud/internal/model"
	"home-hub-cloud/internal/testhttp"
	"home-hub-cloud/internal/usage"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"

	"golang.org/x/crypto/bcrypt"
)

const (
	testPassword = "synthetic-admin-password"
	testDevice   = "synthetic-device-token"
	testIngest   = "synthetic-ingest-token"
	testAPIKey   = "synthetic-deepseek-key"
	testProxy    = "synthetic-proxy-password"
	testAccess   = "synthetic-opencode-access"
	testRefresh  = "synthetic-opencode-refresh"
)

func TestHubHTTPAndSSE(t *testing.T) {
	refreshStarted, allowResponse := make(chan struct{}), make(chan struct{})
	var deepQueries atomic.Int32
	upstream, upstreamClient := testhttp.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/balance":
			if r.Header.Get("Authorization") != "Bearer "+testAPIKey {
				t.Error("DeepSeek 没有使用新保存的 API Key")
			}
			if deepQueries.Add(1) == 1 {
				close(refreshStarted)
				select {
				case <-allowResponse:
				case <-r.Context().Done():
					return
				}
			}
			_, _ = io.WriteString(w, `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"15.272"}]}`)
		case "/console/auth/device/code":
			if r.ParseForm() != nil || r.Form.Get("supports_org_scope") != "true" {
				t.Error("OpenCode 设备码没有请求工作区授权")
			}
			_, _ = io.WriteString(w, `{"device_code":"mock-device-secret","user_code":"HUB-123","verification_uri_complete":"https://opencode.ai/console/device?code=HUB-123","expires_in":600,"interval":1}`)
		case "/console/auth/device/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": testAccess, "refresh_token": testRefresh, "org_id": "wrk_beta", "expires_in": 3600,
			})
		case "/console/api/orgs":
			_, _ = io.WriteString(w, `[{"id":"wrk_alpha","name":"甲"},{"id":"wrk_beta","name":"乙"}]`)
		case "/console/api/go/status":
			if r.Header.Get("Authorization") != "Bearer "+testAccess || r.Header.Get("X-Org-Id") != "wrk_beta" {
				t.Error("OpenCode 首刷没有使用选定组织和授权")
			}
			_, _ = io.WriteString(w, `{"product":"go","access":{"meters":{"week":{"usedMicroCents":"13","limitMicroCents":"100"}}}}`)
		default:
			t.Errorf("意外上游请求 %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "index.html"), []byte("<html>Home Hub</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "app.js"), []byte("const hub = true;"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(assets, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "assets", "app-Abc123cd.js"), []byte("const hub = true;"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := New(ctx, config.Config{
		MasterKey: "synthetic-master", AdminHash: hash, DeviceToken: testDevice, IngestToken: testIngest,
		DataDir: t.TempDir(), StaticDir: assets, SSEHeartbeat: 50 * time.Millisecond,
	}, Options{
		Upstream: providers.Options{Endpoints: map[string]providers.Endpoints{
			providers.DeepSeek: {UsageBase: upstream}, providers.OpenCode: {UsageBase: upstream, AuthBase: upstream},
		}},
		Client:         func(_, _, _ string) (*http.Client, error) { return upstreamClient, nil },
		PhaseHeartbeat: 8 * time.Millisecond, OAuthPollUnit: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, client := testhttp.Pipe()
	client.Timeout = 5 * time.Second
	defer client.CloseIdleConnections()
	done := make(chan error, 1)
	go func() { done <- s.Serve(listener) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("HTTP 和后台工作未及时退出")
		}
	})
	base := "http://hub.test"
	guest := hubClient{t: t, client: client, base: base}
	device := hubClient{t: t, client: client, base: base, token: testDevice}
	ingest := hubClient{t: t, client: client, base: base, token: testIngest}
	guest.call(http.MethodGet, "/healthz", "", http.StatusOK, new(map[string]bool))
	guest.call(http.MethodGet, "/api/admin/me", "", http.StatusUnauthorized, nil)
	guest.call(http.MethodGet, "/api/admin/from-spa", "", http.StatusUnauthorized, nil)
	guest.call(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusUnauthorized, nil)
	ingest.call(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusUnauthorized, nil)
	guest.call(http.MethodGet, "/api/unknown", "", http.StatusNotFound, nil)
	if body := guest.call(http.MethodGet, "/account/detail", "", http.StatusOK, nil).body; !bytes.Contains(body, []byte("Home Hub")) {
		t.Fatal("SPA 路由没有回退到 index.html")
	}
	if body := guest.call(http.MethodGet, "/app.js", "", http.StatusOK, nil).body; !bytes.Contains(body, []byte("hub = true")) {
		t.Fatal("静态资源没有直出")
	}
	if got := guest.call(http.MethodGet, "/assets/app-Abc123cd.js", "", http.StatusOK, nil).header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatal("带哈希的静态资源未设置长期缓存")
	}

	var empty usage.Snapshot
	initial := device.call(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusOK, &empty)
	if empty.ID != 1 || empty.SchemaVersion != 2 || empty.Subscriptions == nil || len(empty.Subscriptions) != 0 || initial.header.Get("ETag") == "" ||
		initial.header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal("空快照或 ETag 不正确")
	}
	device.callWith(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusNotModified, nil, http.Header{
		"If-None-Match": {`"other", W/` + initial.header.Get("ETag")},
	})

	guest.call(http.MethodPost, "/api/admin/login", `{"password":"wrong"}`, http.StatusUnauthorized, nil)
	login := guest.call(http.MethodPost, "/api/admin/login", `{"password":"`+testPassword+`"}`, http.StatusOK, nil)
	cookies := (&http.Response{Header: login.header}).Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("管理登录没有返回安全会话 Cookie")
	}
	admin := guest
	admin.cookie = cookies[0]
	admin.call(http.MethodGet, "/api/admin/me", "", http.StatusOK, nil)

	var settings settingsView
	admin.call(http.MethodPut, "/api/admin/settings", `{"autoRefreshEnabled":false,"autoRefreshMinutes":20,"globalProxyUrl":"http://proxy-user:`+testProxy+`@proxy.test:8080"}`,
		http.StatusOK, &settings)
	if settings.AutoRefreshEnabled || settings.AutoRefreshMinutes != 20 || settings.GlobalProxyURL != "http://proxy.test:8080" {
		t.Fatal("设置更新或代理脱敏不正确")
	}
	admin.call(http.MethodGet, "/api/admin/settings", "", http.StatusOK, &settings)
	admin.call(http.MethodPost, "/api/admin/proxy/test", `{"targetUrl":"file:///private.txt"}`, http.StatusBadRequest, nil)
	admin.call(http.MethodPost, "/api/admin/accounts",
		`{"id":"deep","providerId":"deepseek.api","displayName":"深度账户","apiKey":"`+testAPIKey+`","proxyMode":"custom","proxyUrl":"socks5h://user:`+testProxy+`@proxy.test"}`,
		http.StatusCreated, nil)
	admin.call(http.MethodPost, "/api/admin/accounts",
		`{"id":"pending","providerId":"openai.codex","displayName":"待授权","enabled":false}`, http.StatusCreated, nil)
	var patched accountView
	admin.call(http.MethodPatch, "/api/admin/accounts/deep",
		`{"displayName":"主要账户","proxyMode":"inherit","credential":{"apiKey":"`+testAPIKey+`"}}`, http.StatusOK, &patched)
	if patched.DisplayName != "主要账户" || !patched.HasCredential || patched.ProxyURL != "socks5h://proxy.test:1080" {
		t.Fatal("编辑账号或凭据脱敏不正确")
	}

	rStream, streamCancel := context.WithCancel(t.Context())
	defer streamCancel()
	frames, streamResponse := device.stream(rStream, "/api/v1/stream/usage")
	defer streamResponse.Body.Close()
	for key, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no", "Connection": "keep-alive",
	} {
		if got := streamResponse.Header.Get(key); got != want {
			t.Fatalf("SSE 请求头 %s 不符合协议", key)
		}
	}
	first := frames.next(t)
	if first.name != "usage_snapshot" || json.Unmarshal(first.data, &empty) != nil || len(empty.Subscriptions) != 1 {
		t.Fatal("SSE 首帧没有返回当前快照")
	}
	startID := empty.ID
	if ping := frames.next(t); ping.name != ": ping" {
		t.Fatal("SSE 缺少空闲心跳")
	}
	var refresh struct {
		RequestID string `json:"requestId"`
	}
	device.call(http.MethodPost, "/api/v1/usage/refresh", `{"accountId":"deep","providerId":"ignored.provider"}`, http.StatusAccepted, &refresh)
	if refresh.RequestID == "" {
		t.Fatal("刷新没有返回请求 ID")
	}
	select {
	case <-refreshStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("定向刷新没有调用上游")
	}
	for _, phase := range []string{"waiting", "querying", "querying"} {
		f := frames.nextEvent(t)
		if f.name != "refresh_phase" || phaseOf(t, f, refresh.RequestID) != phase {
			t.Fatalf("刷新缺少 %s 阶段或查询心跳", phase)
		}
	}
	close(allowResponse)
	for f := frames.nextEvent(t); ; f = frames.nextEvent(t) {
		if f.name == "refresh_phase" {
			phase := phaseOf(t, f, refresh.RequestID)
			if phase == "transferring" {
				break
			}
			if phase != "querying" {
				t.Fatalf("意外刷新阶段 %s", phase)
			}
		}
	}
	fresh := frames.nextEvent(t)
	if fresh.name != "usage_snapshot" || json.Unmarshal(fresh.data, &empty) != nil || empty.ID <= startID ||
		empty.Subscriptions[0].Name != "主要账户" || empty.Subscriptions[0].Limits[0].Display.Amount != "15.272" {
		t.Fatal("SSE 没有推送已提交的新快照")
	}
	if terminal := frames.nextEvent(t); phaseOf(t, terminal, refresh.RequestID) != "done" {
		t.Fatal("刷新终止阶段不正确")
	}
	if response := device.call(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusOK, nil); !bytes.Equal(response.body, fresh.data) {
		t.Fatal("GET 快照和 SSE 完整快照不一致")
	}

	var flow usage.OAuthView
	admin.call(http.MethodPost, "/api/admin/oauth/start", `{"providerId":"opencode.go","displayName":"新工作区","proxyMode":"direct"}`, http.StatusAccepted, &flow)
	flowID := flow.FlowID
	if flow.UserCode != "HUB-123" || flow.Status != "pending" || flowID == "" {
		t.Fatal("OAuth 接口没有返回设备码")
	}
	waitFlow(t, admin, flowID, "awaiting_org", &flow)
	if len(flow.Orgs) != 2 {
		t.Fatal("OAuth 工作区选项未公开")
	}
	admin.call(http.MethodPost, "/api/admin/oauth/"+flowID+"/select-org", `{"orgId":"wrk_beta"}`, http.StatusOK, &flow)
	if flow.Status != "authorized" || flow.AccountID == "" {
		t.Fatal("OAuth 账号未成功绑定")
	}
	var order struct{ Accounts []accountView }
	admin.call(http.MethodPost, "/api/admin/accounts/reorder", `{"accountIds":["`+flow.AccountID+`","deep","pending"]}`, http.StatusOK, &order)
	if len(order.Accounts) != 3 || order.Accounts[0].OrgID != "wrk_beta" || order.Accounts[0].OrgName != "乙" ||
		!order.Accounts[0].HasCredential || order.Accounts[1].ID != "deep" {
		t.Fatal("账号排序、授权或组织绑定结果不正确")
	}
	admin.call(http.MethodPost, "/api/admin/oauth/start", `{"accountId":"`+flow.AccountID+`"}`, http.StatusAccepted, &flow)
	admin.call(http.MethodPost, "/api/admin/oauth/"+flow.FlowID+"/cancel", "", http.StatusOK, &flow)
	if flow.Status != "cancelled" {
		t.Fatal("取消 OAuth 接口未返回终止状态")
	}
	admin.call(http.MethodPost, "/api/admin/usage/refresh", `{"providerId":"deepseek.api"}`, http.StatusAccepted, nil)
	var overview struct {
		Snapshot usage.Snapshot
		Accounts []accountView
	}
	admin.call(http.MethodGet, "/api/admin/usage/overview", "", http.StatusOK, &overview)
	if overview.Snapshot.SchemaVersion != 2 || len(overview.Accounts) != 3 ||
		overview.Accounts[1].State.Status != quota.OK || overview.Accounts[1].State.LastSuccessAt == 0 {
		t.Fatal("管理员总览没有快照或详细状态")
	}
	admin.call(http.MethodDelete, "/api/admin/accounts/pending", "", http.StatusNoContent, nil)
	admin.call(http.MethodDelete, "/api/admin/accounts/deep", "", http.StatusNoContent, nil)
	device.call(http.MethodGet, "/api/v1/usage/snapshot", "", http.StatusOK, &empty)
	if len(empty.Subscriptions) != 1 || empty.Subscriptions[0].ProviderID != providers.OpenCode {
		t.Fatal("删除账号后没有重建快照")
	}

	const dev = "/api/v1/devices/mac/report"
	device.call(http.MethodPut, dev, `{"deviceName":"Mac"}`, http.StatusUnauthorized, nil)
	report := `{"deviceName":"开发机","agents":[{"sessionId":"agent-1","harness":"codex","state":"running"}]}`
	ingest.call(http.MethodPut, dev, report, http.StatusOK, nil)
	var detail model.DeviceSnapshot
	device.call(http.MethodGet, "/api/v1/devices/mac", "", http.StatusOK, &detail)
	if !detail.Online || detail.State != model.StateRunning || len(detail.Agents) != 1 {
		t.Fatal("Vibe 上报或既有设备详情协议不兼容")
	}
	device.call(http.MethodGet, "/api/v1/devices", "", http.StatusOK, nil)
	vibeFrames, vibeStream := device.stream(rStream, "/api/v1/stream/devices/mac")
	defer vibeStream.Body.Close()
	if frame := vibeFrames.next(t); frame.name != "snapshot" {
		t.Fatal("Vibe 设备 SSE 初始事件不兼容")
	}
	var devices struct{ Devices []model.DeviceSnapshot }
	admin.call(http.MethodGet, "/api/admin/devices", "", http.StatusOK, &devices)
	if len(devices.Devices) != 1 || len(devices.Devices[0].Agents) != 1 {
		t.Fatal("管理员设备查询缺少会话")
	}
	admin.call(http.MethodPost, "/api/admin/logout", "", http.StatusOK, nil)
	admin.call(http.MethodGet, "/api/admin/me", "", http.StatusUnauthorized, nil)
	cancel()
	if _, err := io.ReadAll(vibeFrames.reader); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("关闭服务后 Vibe SSE 连接未正常结束")
	}
}

func TestEmbeddedSPA(t *testing.T) {
	s, err := New(t.Context(), config.Config{DataDir: t.TempDir(), MasterKey: "synthetic-master"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for _, path := range []string{"/", "/settings", "/subscriptions", "/login"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
			w.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(strings.ToLower(w.Body.String()), "<!doctype html>") {
			t.Fatalf("%s 没有返回可重新验证的内嵌 HTML", path)
		}
	}
	for _, path := range []string{"/api/nonexistent", "/healthz/nonexistent", "/assets/missing.js", "/missing.svg"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound || strings.Contains(strings.ToLower(w.Body.String()), "<!doctype html>") {
			t.Fatalf("%s 应返回 404", path)
		}
	}
}

func TestAdminStreamsAndRefreshReplay(t *testing.T) {
	upstream, upstreamClient := testhttp.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"0.0001"}]}`)
	}))
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var elapsed atomic.Int64
	start := time.Now()
	s, err := New(t.Context(), config.Config{
		DataDir: t.TempDir(), MasterKey: "synthetic-master", AdminHash: hash,
		DeviceToken: testDevice, IngestToken: testIngest, SSEHeartbeat: 40 * time.Millisecond,
	}, Options{
		Now: func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
		Upstream: providers.Options{Endpoints: map[string]providers.Endpoints{
			providers.DeepSeek: {UsageBase: upstream},
		}},
		Client: func(_, _, _ string) (*http.Client, error) { return upstreamClient, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	base, client := testhttp.Start(t, s.Handler())
	guest := hubClient{t: t, client: client, base: base}
	device := hubClient{t: t, client: client, base: base, token: testDevice}
	ingest := hubClient{t: t, client: client, base: base, token: testIngest}
	for _, path := range []string{"/api/admin/providers", "/api/admin/stream/usage", "/api/admin/stream/devices"} {
		guest.call(http.MethodGet, path, "", http.StatusUnauthorized, nil)
		device.call(http.MethodGet, path, "", http.StatusUnauthorized, nil)
	}
	login := guest.call(http.MethodPost, "/api/admin/login", `{"password":"`+testPassword+`"}`, http.StatusOK, nil)
	admin := guest
	admin.cookie = (&http.Response{Header: login.header}).Cookies()[0]
	var catalog struct{ Providers []providers.Metadata }
	admin.call(http.MethodGet, "/api/admin/providers", "", http.StatusOK, &catalog)
	wants := []struct {
		id, defaultMode string
		modes           []string
	}{
		{providers.Codex, "oauth", []string{"oauth"}},
		{providers.Kimi, "oauth", []string{"oauth", "api_key"}},
		{providers.OpenCode, "oauth", []string{"oauth", "token"}},
		{providers.Grok, "oauth", []string{"oauth"}},
		{providers.Ollama, "api_key", []string{"api_key"}},
		{providers.DeepSeek, "api_key", []string{"api_key"}},
	}
	if len(catalog.Providers) != len(wants) {
		t.Fatalf("供应商数量错误，得到 %d", len(catalog.Providers))
	}
	for i, got := range catalog.Providers {
		want := wants[i]
		if got.ID != want.id || got.NameZH == "" || got.NameEN == "" || got.BrandColor == "" || got.DefaultDisplayName == "" ||
			got.DefaultAuthMode != want.defaultMode || !slices.Equal(got.AuthModes, want.modes) ||
			got.SupportsOrg != (want.id == providers.OpenCode) || got.SupportsRegion != (want.id == providers.Kimi) {
			t.Fatalf("供应商元信息不符：%+v", got)
		}
		if got.SupportsRegion && (got.DefaultRegion != providers.China || len(got.Regions) != 2 ||
			got.Regions[0].ID != providers.China || got.Regions[1].ID != providers.Global) {
			t.Fatalf("Kimi 地区选项不符：%+v", got.Regions)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	usageFrames, usageStream := admin.stream(ctx, "/api/admin/stream/usage")
	defer usageStream.Body.Close()
	var snapshot usage.Snapshot
	first := usageFrames.next(t)
	if first.name != "usage_snapshot" || json.Unmarshal(first.data, &snapshot) != nil || len(snapshot.Subscriptions) != 0 {
		t.Fatal("管理用量流的初始快照无效")
	}
	if usageFrames.next(t).name != ": ping" {
		t.Fatal("管理用量流缺少心跳")
	}
	admin.call(http.MethodPost, "/api/admin/accounts", `{"id":"deep","providerId":"deepseek.api","apiKey":"`+testAPIKey+`"}`, http.StatusCreated, nil)
	update := usageFrames.nextEvent(t)
	if update.name != "usage_snapshot" || json.Unmarshal(update.data, &snapshot) != nil || len(snapshot.Subscriptions) != 1 {
		t.Fatal("管理用量流没有收到账号变更")
	}
	var refresh struct{ RequestID string }
	admin.call(http.MethodPost, "/api/admin/refresh", `{"accountId":"deep"}`, http.StatusAccepted, &refresh)
	for {
		event := usageFrames.nextEvent(t)
		if event.name == "refresh_phase" && phaseOf(t, event, refresh.RequestID) == "done" {
			break
		}
	}

	for _, stream := range []struct {
		path string
		user hubClient
	}{
		{"/api/v1/stream/usage", device},
		{"/api/admin/stream/usage", admin},
	} {
		for _, age := range []time.Duration{59 * time.Second, 61 * time.Second} {
			elapsed.Store(int64(age))
			frames, response := stream.user.stream(ctx, stream.path)
			initial, next := frames.next(t), frames.next(t)
			_ = response.Body.Close()
			if initial.name != "usage_snapshot" || json.Unmarshal(initial.data, &snapshot) != nil ||
				len(snapshot.Subscriptions) != 1 || len(snapshot.Subscriptions[0].Limits) != 1 ||
				snapshot.Subscriptions[0].Limits[0].Display.Amount != "0.0001" {
				t.Fatal("重连未先发送完整的已提交快照")
			}
			if age < time.Minute && phaseOf(t, next, refresh.RequestID) != "done" {
				t.Fatal("重连未补发最近的刷新终态")
			}
			if age > time.Minute && next.name != ": ping" {
				t.Fatal("重连收到了过期刷新阶段")
			}
		}
	}

	const reportPath = "/api/v1/devices/mac/report"
	agents := make([]model.Agent, model.MaxAgents+1)
	for i := range agents {
		agents[i] = model.Agent{SessionID: strconv.Itoa(i), Harness: "codex", State: model.StateRunning, UpdatedAt: start.Unix() - 10}
	}
	report := func() {
		t.Helper()
		data, err := json.Marshal(model.Report{DeviceName: "开发机", Agents: agents})
		if err != nil {
			t.Fatal(err)
		}
		ingest.call(http.MethodPut, reportPath, string(data), http.StatusOK, nil)
	}
	report()
	frames, response := admin.stream(ctx, "/api/admin/stream/devices")
	defer response.Body.Close()
	var devices struct {
		ServerTime int64
		Devices    []struct {
			model.DeviceSummary
			Agents []struct {
				model.Agent
				StateSince int64
			}
		}
	}
	initial := frames.next(t)
	if initial.name != "snapshot" || json.Unmarshal(initial.data, &devices) != nil || devices.ServerTime == 0 ||
		len(devices.Devices) != 1 || len(devices.Devices[0].Agents) != len(agents) || devices.Devices[0].State != model.StateRunning {
		t.Fatal("管理设备流未发送完整初始设备及会话快照")
	}
	if frames.next(t).name != ": ping" {
		t.Fatal("管理设备流缺少心跳")
	}
	agents[0].State, agents[0].UpdatedAt = model.StateWaitingInput, start.Unix()-2
	agents[1].UpdatedAt = start.Unix() - 1
	report()
	update = frames.nextEvent(t)
	if update.name != "snapshot" || json.Unmarshal(update.data, &devices) != nil || devices.Devices[0].State != model.StateWaitingInput ||
		devices.Devices[0].Counts.Waiting != 1 || devices.Devices[0].Agents[0].StateSince != start.Unix()-2 ||
		devices.Devices[0].Agents[1].StateSince != start.Unix()-10 {
		t.Fatal("管理设备流未更新设备状态、会话或当前状态起始时间")
	}
	var legacy model.DeviceSnapshot
	device.call(http.MethodGet, "/api/v1/devices/mac", "", http.StatusOK, &legacy)
	if len(legacy.Agents) != model.MaxAgents || legacy.Counts.Running != len(agents)-1 {
		t.Fatal("设备端会话容量或总计数发生变化")
	}
	admin.call(http.MethodPost, "/api/admin/logout", "", http.StatusOK, nil)
	for _, stream := range []streamReader{frames, usageFrames} {
		if _, err := io.ReadAll(stream.reader); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("注销后管理 SSE 未正常关闭：%v", err)
		}
	}
}

type hubClient struct {
	t           *testing.T
	client      *http.Client
	base, token string
	cookie      *http.Cookie
}

type hubResponse struct {
	header http.Header
	body   []byte
}

func (c hubClient) request(ctx context.Context, method, path, body string) *http.Request {
	c.t.Helper()
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	return r
}

func (c hubClient) call(method, path, body string, code int, out any) hubResponse {
	c.t.Helper()
	return c.callWith(method, path, body, code, out, nil)
}

func (c hubClient) callWith(method, path, body string, code int, out any, headers http.Header) hubResponse {
	c.t.Helper()
	r := c.request(c.t.Context(), method, path, body)
	for key, values := range headers {
		r.Header[key] = values
	}
	resp, err := c.client.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	checkSecrets(c.t, data)
	if resp.StatusCode != code {
		c.t.Fatalf("%s %s 返回 %d，期望 %d，响应 %s", method, path, resp.StatusCode, code, data)
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		c.t.Fatalf("%s %s 响应不是合法 JSON", method, path)
	}
	return hubResponse{resp.Header, data}
}

func (c hubClient) stream(ctx context.Context, target string) (streamReader, *http.Response) {
	c.t.Helper()
	resp, err := c.client.Do(c.request(ctx, http.MethodGet, target, ""))
	if err != nil {
		c.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		c.t.Fatalf("SSE 错误状态 %d", resp.StatusCode)
	}
	return streamReader{bufio.NewReader(resp.Body)}, resp
}

type streamReader struct{ reader *bufio.Reader }
type sseEvent struct {
	name string
	data []byte
}

func (r streamReader) next(t *testing.T) sseEvent {
	t.Helper()
	var f sseEvent
	for {
		line, err := r.reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "":
			checkSecrets(t, f.data)
			return f
		case line == ": ping":
			f.name = line
		case strings.HasPrefix(line, "event: "):
			f.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			f.data = []byte(strings.TrimPrefix(line, "data: "))
		}
	}
}

func (r streamReader) nextEvent(t *testing.T) sseEvent {
	t.Helper()
	for {
		if event := r.next(t); event.name != ": ping" {
			return event
		}
	}
}

func phaseOf(t *testing.T, event sseEvent, want string) string {
	t.Helper()
	var phase struct{ RequestID, Phase string }
	if event.name != "refresh_phase" || json.Unmarshal(event.data, &phase) != nil || phase.RequestID != want {
		t.Fatal("刷新阶段事件格式或请求 ID 不正确")
	}
	return phase.Phase
}

func waitFlow(t *testing.T, c hubClient, id, status string, output *usage.OAuthView) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.call(http.MethodGet, "/api/admin/oauth/"+id, "", http.StatusOK, output)
		if output.Status == status {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("未达到 OAuth 状态 %s", status)
}

func checkSecrets(t *testing.T, data []byte) {
	t.Helper()
	for _, secret := range []string{testPassword, testDevice, testIngest, testAPIKey, testProxy, testAccess, testRefresh, "mock-device-secret", "synthetic-master"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("响应泄露明文凭据")
		}
	}
}
