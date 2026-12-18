package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type mockAgy func(context.Context, agyCommand) ([]byte, error)

func (f mockAgy) run(ctx context.Context, _ string, command agyCommand) ([]byte, error) {
	return f(ctx, command)
}

func agyOutputFor(want agyCommand, output string, err error) mockAgy {
	return func(_ context.Context, command agyCommand) ([]byte, error) {
		if command != want {
			return nil, errors.New("意外的 agy 命令")
		}
		return []byte(output), err
	}
}

// 让当前测试程序兼作跨平台的假 agy，验证真实的子进程、参数和输出限制。
func TestMain(m *testing.M) {
	mode := os.Getenv("VIBE_TEST_AGY_MODE")
	if mode == "" {
		os.Exit(m.Run())
	}
	// 所有假 agy 子进程都必须收到禁用自动更新的开关，否则使用独立退出码失败。
	if os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE") != "true" {
		fmt.Fprintln(os.Stderr, "AGY_CLI_DISABLE_AUTO_UPDATE 必须为 true")
		os.Exit(7)
	}
	if trace := os.Getenv("VIBE_TEST_AGY_TRACE"); trace != "" {
		f, err := os.OpenFile(trace, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(6)
		}
		fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
		f.Close()
	}
	switch strings.Join(os.Args[1:], " ") {
	case "--version":
		if mode == "timeout" {
			time.Sleep(time.Minute)
		}
		fmt.Fprintln(os.Stderr, "Antigravity CLI v1.5.32 (test)")
	case "login --status":
		fmt.Fprintln(os.Stdout, "Signed in as ignored@example.com")
		os.Exit(2)
	case "usage --json":
		if mode == "overflow" {
			fmt.Print(strings.Repeat("x", agyOutputLimit+1))
			time.Sleep(time.Minute)
		}
		if os.Getenv("VIBE_TOKEN") != "" || os.Getenv("VIBE_AGY_PROXY_URL") != "" {
			os.Exit(3)
		}
		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			if os.Getenv(key) != "http://child-proxy:8080" {
				os.Exit(4)
			}
		}
		fmt.Fprintln(os.Stderr, "不属于 JSON 的诊断信息")
		fmt.Print(`{"test":true}`)
	default:
		os.Exit(5)
	}
}

func agyTestBinary(t *testing.T, mode string) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIBE_TEST_AGY_MODE", mode)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return path
}

func TestResolveAgyBinary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	if _, ok := resolveAgyBinary(""); ok {
		t.Fatal("在空环境中检测到了 agy")
	}
	install := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(override, want string) {
		t.Helper()
		if got, ok := resolveAgyBinary(override); got != want || ok != (want != "") {
			t.Fatalf("解析 agy 得到 %q，期望 %q", got, want)
		}
	}
	name := "agy"
	if runtime.GOOS == "windows" {
		name = "agy.exe"
		fallback := filepath.Join(home, "AppData", "Local", "agy", "bin", name)
		install(fallback)
		check("", fallback)
		local := filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin", name)
		install(local)
		check("", local)
	} else {
		fallback := filepath.Join(home, ".local", "bin", name)
		install(fallback)
		check("", fallback)
	}
	onPath := filepath.Join(home, "bin", name)
	install(onPath)
	t.Setenv("PATH", filepath.Dir(onPath))
	check("", onPath)
	override := filepath.Join(home, "用户目录", name)
	install(override)
	check(override, override)
	check(home, "")
	check(filepath.Join(home, "missing"), "")
}

func TestAgyExec(t *testing.T) {
	path := agyTestBinary(t, "normal")
	t.Setenv("HTTP_PROXY", "http://parent-proxy")
	t.Setenv("VIBE_TOKEN", "private-token")
	t.Setenv("VIBE_AGY_PROXY_URL", "http://private-proxy")
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "false")
	runner := agyExec{proxyURL: "http://child-proxy:8080"}
	if _, err := runner.run(t.Context(), path, "login"); err == nil {
		t.Fatal("执行了白名单外的命令")
	}
	if version, err := readAgyVersion(t.Context(), runner, path); version != "1.5.32" || err != nil {
		t.Fatalf("读取版本失败：%s，%v", version, err)
	}
	if state, email, err := readAgyLogin(t.Context(), runner, path); state != "signed_out" || email != "" || err != nil {
		t.Fatalf("未将非零退出码识别为登出：%s，%s，%v", state, email, err)
	}
	if raw, err := readAgyUsage(t.Context(), runner, path); err != nil || string(raw) != `{"test":true}` ||
		os.Getenv("HTTP_PROXY") != "http://parent-proxy" || os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE") != "false" {
		t.Fatalf("代理环境隔离或标准输出读取失败：%s，%v", raw, err)
	}
	t.Setenv("VIBE_TEST_AGY_MODE", "overflow")
	if raw, err := readAgyUsage(t.Context(), runner, path); !errors.Is(err, errAgyOutputLimit) || raw != nil {
		t.Fatalf("没有中止超限输出：%v", err)
	}
	t.Setenv("VIBE_TEST_AGY_MODE", "timeout")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := readAgyVersion(ctx, runner, path); !errors.Is(err, errAgyTimeout) {
		t.Errorf("没有遵守上层超时：%v", err)
	}
}

func TestAgyEnvironment(t *testing.T) {
	countKey := func(env []string, key string) (int, string) {
		t.Helper()
		count, value := 0, ""
		for _, entry := range env {
			k, v, _ := strings.Cut(entry, "=")
			if strings.EqualFold(k, key) {
				count++
				value = v
			}
		}
		return count, value
	}
	parent := []string{
		"agy_cli_disable_auto_update=0",
		"AGY_CLI_DISABLE_AUTO_UPDATE=false",
		"VIBE_TOKEN=vibe-token",
		"vibe_agy_proxy_url=http://private-proxy",
		"HTTP_PROXY=http://parent-proxy",
		"HTTPS_PROXY=http://parent-proxy",
		"ALL_PROXY=http://parent-proxy",
		"http_proxy=http://parent-proxy",
		"https_proxy=http://parent-proxy",
		"all_proxy=http://parent-proxy",
		"KEEP=1",
	}
	for _, tc := range []struct {
		name, proxy string
		wantProxy   string
	}{
		{"注入代理", "http://child-proxy:8080", "http://child-proxy:8080"},
		{"不注入代理", "", "http://parent-proxy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := agyEnvironment(parent, tc.proxy)
			if count, value := countKey(env, "AGY_CLI_DISABLE_AUTO_UPDATE"); count != 1 || value != "true" {
				t.Errorf("自动更新开关去重或替换失败：出现 %d 次，值 %q", count, value)
			}
			for _, key := range []string{"VIBE_TOKEN", "VIBE_AGY_PROXY_URL"} {
				if count, _ := countKey(env, key); count != 0 {
					t.Errorf("敏感变量 %s 未被剔除", key)
				}
			}
			for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
				if count, value := countKey(env, key); count != 2 || value != tc.wantProxy {
					t.Errorf("代理变量 %s 处理错误：出现 %d 次，值 %q", key, count, value)
				}
			}
			if !slices.Contains(env, "KEEP=1") {
				t.Error("普通环境变量未保留")
			}
		})
	}
	if count, value := countKey(agyEnvironment([]string{"PATH=/usr/bin"}, ""), "AGY_CLI_DISABLE_AUTO_UPDATE"); count != 1 || value != "true" {
		t.Errorf("缺少自动更新开关时未追加：出现 %d 次，值 %q", count, value)
	}
}

func TestAgyVersion(t *testing.T) {
	for _, tc := range []struct {
		output, version string
		supported       bool
	}{
		{"agy 1.5.21", "1.5.21", false},
		{"v1.5.22", "1.5.22", true},
		{"Antigravity CLI version: 1.5.32-rc.1+build (darwin)\n", "1.5.32", true},
		{"1.5.100", "1.5.100", true},
		{"1.10.0", "1.10.0", true},
		{"2.0.0", "2.0.0", true},
		{"1.4.999", "1.4.999", false},
		{"0.999.999", "0.999.999", false},
		{"1.5", "", false}, {"dev", "", false}, {"1.2.3.4", "", false}, {"", "", false},
	} {
		if got := extractAgyVersion(tc.output); got != tc.version || supportsAgyUsage(tc.output) != tc.supported {
			t.Errorf("版本 %q 提取为 %q，支持状态不符合预期", tc.output, got)
		}
	}
}

func TestAgyLogin(t *testing.T) {
	for _, tc := range []struct {
		output       string
		err          error
		state, email string
	}{
		{"Signed in as User+Dev@GMAIL.COM (Google OAuth).", nil, "signed_in", "user+dev@gmail.com"},
		{"\r\nSIGNED IN AS <A.B@team.example.org>.", nil, "signed_in", "a.b@team.example.org"},
		{"Signed in as x@y.com", errAgyExit, "signed_out", ""},
		{"Not signed in.", nil, "signed_out", ""},
		{"unknown private", nil, "error", ""},
		{"", errors.New("private"), "error", ""},
	} {
		state, email, err := readAgyLogin(t.Context(), agyOutputFor(agyLoginStatus, tc.output, tc.err), "mock")
		if state != tc.state || email != tc.email || (err != nil) != (tc.state == "error") || err != nil && strings.Contains(err.Error(), "private") {
			t.Errorf("登录状态错误：%s，%s，%v", state, email, err)
		}
	}
}

func TestAgyUsageValidation(t *testing.T) {
	const object = `{"unknown" : [9007199254740993, {"future":null}]}`
	atLimit := object + strings.Repeat(" ", agyOutputLimit-len(object))
	for _, tc := range []struct{ input, want string }{
		{atLimit, object}, {"\n" + object + "\r\n", object}, {atLimit + " ", ""},
		{"", ""}, {" \n", ""}, {"null", ""}, {"[]", ""}, {"{ }", ""}, {"true", ""}, {"42", ""},
		{`"str"`, ""}, {`{"bad":}`, ""}, {`{"a":1}{}`, ""},
	} {
		got, err := readAgyUsage(t.Context(), agyOutputFor(agyUsage, tc.input, nil), "mock")
		if string(got) != tc.want || (err == nil) != (tc.want != "") || len(tc.input) > agyOutputLimit && !errors.Is(err, errAgyOutputLimit) {
			t.Errorf("长度 %d 的额度输出校验失败：%v", len(tc.input), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &agyOutput{cancel: cancel}
	if n, err := out.Write(make([]byte, agyOutputLimit+8)); !errors.Is(err, errAgyOutputLimit) ||
		n != agyOutputLimit || len(out.data) != agyOutputLimit || ctx.Err() == nil {
		t.Error("超出 256 KiB 后没有截断输出并取消子进程")
	}
}

const testAgyRaw = `{"future":9007199254740993,"models":[null,{"fraction":0.125}]}`

func testAgyConfig(t *testing.T) Config {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Config{
		AgyBinPath: path, DeviceID: "work", DeviceName: "开发机", DSHSessionsDir: "off",
		RelayURL: "http://relay.test", Token: "test-device-token", AgyProxyURL: "https://secret-user:secret-password@proxy",
	}
}

func successfulAgy(_ context.Context, command agyCommand) ([]byte, error) {
	switch command {
	case agyVersion:
		return []byte("agy v1.5.32"), nil
	case agyLoginStatus:
		return []byte("Signed in as Dev@Example.org (Google OAuth)."), nil
	case agyUsage:
		return []byte(testAgyRaw), nil
	default:
		return nil, errors.New("意外的 agy 命令")
	}
}

func TestAntigravityReports(t *testing.T) {
	for _, tc := range []struct {
		name             string
		fail             agyCommand
		err              error
		auth, email, raw string
	}{
		{"已登录", "", nil, "signed_in", "dev@example.org", testAgyRaw},
		{"未登录", agyLoginStatus, errAgyExit, "signed_out", "", "null"},
		{"读取登录失败", agyLoginStatus, context.DeadlineExceeded, "error", "", "null"},
		{"读取余量失败", agyUsage, errors.New("secret-password test-device-token"), "error", "dev@example.org", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testAgyConfig(t)
			base, client := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != "/hub/api/v1/usage/antigravity/report" ||
					r.Header.Get("Authorization") != "Bearer "+cfg.Token || r.Header.Get("Content-Type") != "application/json" {
					t.Error("余量上报方法、路径或鉴权错误")
				}
				body, err := io.ReadAll(r.Body)
				var fields map[string]json.RawMessage
				var report antigravityReport
				if err != nil || json.Unmarshal(body, &fields) != nil || len(fields) != 8 ||
					json.Unmarshal(body, &report) != nil || bytes.Contains(body, []byte(cfg.Token)) || bytes.Contains(body, []byte("secret-")) {
					t.Error("余量上报正文无效或包含凭据")
				}
				for _, key := range []string{"deviceId", "deviceName", "cliVersion", "capturedAt", "authStatus", "accountEmail", "rawUsage", "errorMessage"} {
					if fields[key] == nil {
						t.Errorf("缺少 %s", key)
					}
				}
				if report.DeviceID != cfg.DeviceID || report.DeviceName != cfg.DeviceName || report.CLIVersion != "1.5.32" ||
					report.CapturedAt < time.Now().Unix()-5 || report.CapturedAt > time.Now().Unix() || report.AuthStatus != tc.auth ||
					report.AccountEmail != tc.email || string(report.RawUsage) != tc.raw || (report.ErrorMessage != "") != (tc.auth == "error") {
					t.Error("余量数据或登录状态不符")
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, `{"recommendedIntervalSeconds":480,"matched":true,"accountId":"account-1","applied":true,"status":"ok"}`)
			}))
			cfg.RelayURL = base + "/hub/api/v1/"
			var calls []agyCommand
			runner := mockAgy(func(ctx context.Context, cmd agyCommand) ([]byte, error) {
				calls = append(calls, cmd)
				if cmd == tc.fail {
					return []byte("secret-password"), tc.err
				}
				return successfulAgy(ctx, cmd)
			})
			status, interval := newAntigravityUsage(cfg, runner).syncOnce(t.Context(), client)
			want := []agyCommand{agyVersion, agyLoginStatus}
			if tc.fail != agyLoginStatus {
				want = append(want, agyUsage)
			}
			if !slices.Equal(calls, want) || interval != 480*time.Second || !status.Enabled || !status.CLIInstalled ||
				status.CLIPath != cfg.AgyBinPath || !status.VersionSupported || status.AuthStatus != tc.auth ||
				status.AccountEmail != tc.email || !status.Matched || status.AccountID != "account-1" ||
				(status.LastError != "") != (tc.auth == "error") || (status.LastSuccessAt == 0) != (tc.auth == "error") {
				t.Fatalf("采集顺序或本机状态错误：%v，%+v", calls, status)
			}
		})
	}
}

func TestAntigravityReportErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		hint string
	}{
		{http.StatusUnauthorized, "鉴权失败"}, {http.StatusServiceUnavailable, "中转服务异常"},
		{http.StatusOK, "响应无效"},
	} {
		cfg := testAgyConfig(t)
		base, client := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(tc.code)
			_, _ = io.WriteString(w, cfg.Token+" "+cfg.AgyProxyURL)
		}))
		cfg.RelayURL = base
		status, interval := newAntigravityUsage(cfg, mockAgy(successfulAgy)).syncOnce(t.Context(), client)
		if !strings.Contains(status.LastError, tc.hint) || strings.Contains(status.LastError, cfg.Token) ||
			strings.Contains(status.LastError, "secret-") || status.LastSuccessAt != 0 || interval != 600*time.Second {
			t.Errorf("HTTP %d 未安全处理异常响应", tc.code)
		}
	}
}

type usageTransport func(*http.Request) (*http.Response, error)

func (f usageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return f(r)
}

func TestAntigravitySchedule(t *testing.T) {
	cfg := testAgyConfig(t)
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		client := &http.Client{Transport: usageTransport(func(*http.Request) (*http.Response, error) {
			intervals := []int{10, 720, 1800, 0}
			seconds := intervals[int(calls.Add(1)-1)%len(intervals)]
			body := fmt.Sprintf(`{"recommendedIntervalSeconds":%d}`, seconds)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		d, err := newDaemon(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		u := newAntigravityUsage(cfg, mockAgy(successfulAgy))
		d.usage = u
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go u.run(ctx, client)
		check := func(wantCalls int, next time.Duration) {
			t.Helper()
			synctest.Wait()
			status := u.snapshot()
			if calls := int(calls.Load()); calls != wantCalls || status.NextSyncAt != time.Now().Add(next).Unix() || status.LastSuccessAt != status.LastAttemptAt {
				t.Fatalf("收到 %d 次上报，期望 %d 次，距下次 %d 秒，期望 %v，状态 %+v", calls, wantCalls, status.NextSyncAt-time.Now().Unix(), next, status)
			}
		}
		hook := func(harness, name string) {
			t.Helper()
			body, _ := json.Marshal(Event{Harness: harness, Name: name, SessionID: "test"})
			w := httptest.NewRecorder()
			d.receiveEvent(w, httptest.NewRequest(http.MethodPost, "/events", bytes.NewReader(body)))
			if w.Code != http.StatusNoContent {
				t.Fatal("Hook 事件未被接受")
			}
		}
		check(1, 300*time.Second)
		time.Sleep(300 * time.Second)
		check(2, 720*time.Second)
		hook(Claude, stop)
		hook(Antigravity, postInvocation)
		check(2, 720*time.Second)
		for i := range 3 {
			time.Sleep(10 * time.Second)
			hook(Antigravity, stop)
			check(2, time.Duration(50-i*10)*time.Second)
		}
		time.Sleep(29 * time.Second)
		check(2, time.Second)
		time.Sleep(time.Second)
		check(3, 900*time.Second)
		time.Sleep(61 * time.Second)
		hook(Antigravity, stop)
		check(3, 2*time.Second)
		time.Sleep(time.Second)
		hook(Antigravity, stop)
		check(3, time.Second)
		time.Sleep(time.Second)
		check(4, 600*time.Second)
		hook(Antigravity, stop)
		check(4, time.Minute)
		if _, err := u.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		check(5, 300*time.Second)
		time.Sleep(time.Minute)
		check(5, 240*time.Second)
	})
}

func TestAntigravityDetection(t *testing.T) {
	cfg := testAgyConfig(t)
	cfg.AgyBinPath = filepath.Join(t.TempDir(), "agy")
	client := &http.Client{Transport: usageTransport(func(*http.Request) (*http.Response, error) {
		t.Error("缺失、禁用或版本过低时不应上报")
		return nil, errors.New("意外的请求")
	})}
	cfg.AntigravityUsageEnabled = new(false)
	disabled := newAntigravityUsage(cfg, nil)
	disabled.onStop(time.Now())
	w := httptest.NewRecorder()
	d := &daemon{config: cfg, usage: disabled}
	d.receiveAntigravityRefresh(w, httptest.NewRequest(http.MethodPost, "/antigravity/refresh", nil))
	var status AntigravityStatus
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || status != (AntigravityStatus{}) || len(disabled.wake) != 0 {
		t.Fatal("显式关闭后仍然调度了同步或未返回禁用状态")
	}
	cfg.AntigravityUsageEnabled = new(true)
	if status, _ := newAntigravityUsage(cfg, nil).syncOnce(t.Context(), client); !status.Enabled || status.CLIInstalled || status.LastError == "" {
		t.Fatal("显式启用但缺少 agy 时未报告错误")
	}
	cfg.AntigravityUsageEnabled = nil
	synctest.Test(t, func(t *testing.T) {
		u := newAntigravityUsage(cfg, agyOutputFor(agyVersion, "agy 1.5.21", nil))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go u.run(ctx, client)
		synctest.Wait()
		if status := u.snapshot(); status.Enabled || status.CLIInstalled || status.LastError != "" || status.NextSyncAt != time.Now().Unix()+600 {
			t.Error("自动模式未安装 agy 时应保持空闲并允许定时重试")
		}
		writeTestFile(t, cfg.AgyBinPath, "")
		status, err := u.refresh(ctx)
		if err != nil || !status.Enabled || !status.CLIInstalled || status.VersionSupported ||
			status.CLIVersion != "1.5.21" || !strings.Contains(status.LastError, "1.5.22") {
			t.Error("手动刷新未重新探测旧版 agy 并提示升级")
		}
		if err := os.Remove(cfg.AgyBinPath); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if status := u.snapshot(); status.Enabled || status.CLIInstalled || status.LastError != "" || status.LastAttemptAt != time.Now().Unix() {
			t.Fatal("定时同步未重新检测 agy 的安装状态")
		}
	})
}
