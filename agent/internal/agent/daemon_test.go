package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"home-hub-cloud/agent/internal/model"
	"home-hub-cloud/agent/internal/testhttp"
)

func TestDaemonRelay(t *testing.T) {
	// 模拟中转端的独立读写鉴权、设备寻址和快照聚合，保留真实的 HTTP 往返。
	var latest atomic.Pointer[model.DeviceSnapshot]
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/devices/{id}/report", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ingest-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var report model.Report
		if r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, model.MaxReportBytes)).Decode(&report) != nil || report.Agents == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		counts, agents := model.SummarizeAgents(report.Agents)
		now := time.Now().Unix()
		latest.Store(&model.DeviceSnapshot{
			DeviceSummary: model.DeviceSummary{
				DeviceID: r.PathValue("id"), DeviceName: report.DeviceName, Online: true,
				State: counts.OnlineState(), Counts: counts, UpdatedAt: now,
			},
			ServerTime: now, Agents: agents,
		})
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /api/v1/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer view-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		snapshot := latest.Load()
		if snapshot == nil || snapshot.DeviceID != r.PathValue("id") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(snapshot)
	})
	base, remoteClient := startTestHTTP(t, mux)
	config := Config{
		RelayURL: base, Token: "ingest-test", DeviceID: "编译机 1",
		DeviceName: " 开发机\n甲 ", SocketPath: filepath.Join(t.TempDir(), "s"), DSHSessionsDir: "off",
	}
	d, err := newDaemon(config, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	var localHTTPClient *localClient
	listener, err := listenLocal(config.SocketPath)
	switch {
	case errors.Is(err, os.ErrPermission):
		t.Log("执行环境禁止绑定本机端点，改用内存连接验证代理 HTTP 链路")
		pipe, client := testhttp.Pipe()
		listener = &localListener{Listener: pipe}
		localHTTPClient = &localClient{Client: client, baseURL: "http://vibe-agent"}
		defer localHTTPClient.CloseIdleConnections()
	case err != nil:
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		err := d.serve(ctx, listener, remoteClient)
		done <- err
		close(done)
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("代理退出错误：%v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("本机代理未能及时退出")
		}
	}()

	local := func(counts model.Counts) StatusSnapshot {
		return await(t, func() (StatusSnapshot, bool) {
			if localHTTPClient != nil {
				status, err := queryStatus(ctx, localHTTPClient)
				return status, err == nil && status.Counts == counts && status.LastReportAt > 0
			}
			status, err := QueryStatus(ctx, config.SocketPath)
			return status, err == nil && status.Counts == counts && status.LastReportAt > 0
		})
	}
	remote := func(counts model.Counts) model.DeviceSnapshot {
		return await(t, func() (model.DeviceSnapshot, bool) {
			snapshot, err := remoteSnapshot(ctx, remoteClient, base, config.DeviceID)
			return snapshot, err == nil && snapshot.Counts == counts
		})
	}
	hook := func(harness, event, payload, want string) {
		t.Helper()
		var output bytes.Buffer
		options := HookOptions{Harness: harness, Event: event, SocketPath: config.SocketPath}
		if localHTTPClient == nil {
			RunHook(ctx, options, strings.NewReader(payload), &output)
		} else {
			runHook(ctx, options, strings.NewReader(payload), &output, func(ctx context.Context, event Event) {
				sendHook(ctx, localHTTPClient, event)
			})
		}
		if output.String() != want {
			t.Fatalf("%s %s 输出 %q，期望 %q", harness, event, output.String(), want)
		}
	}

	if snapshot := local(model.Counts{}); snapshot.State != model.StateIdle || snapshot.Agents == nil || snapshot.DeviceName != "开发机 甲" ||
		!snapshot.Connected || snapshot.RelayURL != base || snapshot.LastError != "" || snapshot.LastLatencyMs < 0 {
		t.Fatalf("本机初次上报状态有误，得到 %+v", snapshot)
	}
	if snapshot := remote(model.Counts{}); snapshot.DeviceID != config.DeviceID || snapshot.Agents == nil || !snapshot.Online {
		t.Fatalf("云端初次上报状态有误，得到 %+v", snapshot)
	}

	hook(Codex, "", `{"session_id":"same","hook_event_name":"SessionStart","cwd":"/workspace/天气灯","title":"中文项目标题"}`, "")
	local(model.Counts{Idle: 1})
	hook(Codex, userPromptSubmit, `{"session_id":"same","detail":"检查 TEST_SECRET=fixture-secret"}`, "")
	if snapshot := remote(model.Counts{Running: 1}); snapshot.State != model.StateRunning || len(snapshot.Agents) != 1 ||
		snapshot.Agents[0].Project != "天气灯" || snapshot.Agents[0].Title != "中文项目标题" ||
		snapshot.Agents[0].Detail != "检查 TEST_SECRET=[已脱敏]" {
		t.Fatalf("云端会话字段有误，得到 %+v", snapshot)
	}
	hook(Codex, permissionRequest, `{"session_id":"same"}`, "")
	hook(Codex, postToolUse, `{"session_id":"same","detail":"自动授权完成"}`, "")
	local(model.Counts{Running: 1})
	hook(Codex, permissionRequest, `{"session_id":"same","detail":"等待手动授权"}`, "")
	if snapshot := local(model.Counts{Running: 1}); snapshot.State != model.StateRunning {
		t.Fatal("防抖期间立即切换到了等待状态")
	}
	if snapshot := remote(model.Counts{Waiting: 1}); snapshot.State != model.StateWaitingInput || snapshot.Agents[0].Detail != "等待手动授权" {
		t.Fatalf("防抖后等待状态有误，得到 %+v", snapshot)
	}

	hook(Antigravity, "", `{"conversationId":"same","hookEventName":"PreInvocation","cwd":"/workspace/问答"}`, "{}\n")
	hook(Antigravity, preToolUse, `{"conversationId":"same","toolCall":{"name":"run_command"}}`, "{\"decision\":\"allow\"}\n")
	local(model.Counts{Waiting: 1, Running: 1})
	hook(Antigravity, preToolUse, `{"conversationId":"same","toolCall":{"name":"ask_question"}}`, "{\"decision\":\"allow\"}\n")
	if snapshot := remote(model.Counts{Waiting: 2}); len(snapshot.Agents) != 2 || snapshot.Agents[0].Harness == snapshot.Agents[1].Harness {
		t.Fatalf("同名会话发生冲突，得到 %+v", snapshot)
	}
	hook(Antigravity, postInvocation, `{"conversationId":"same"}`, "{}\n")
	local(model.Counts{Waiting: 1, Running: 1})
	hook(Antigravity, stop, `{"conversationId":"same","fullyIdle":true}`, "{}\n")
	local(model.Counts{Waiting: 1, Idle: 1})
	hook(Antigravity, sessionEnd, `{"conversationId":"same"}`, "{}\n")
	hook(Codex, sessionEnd, `{"session_id":"same"}`, "")
	remote(model.Counts{})
	hook(Claude, "", `{"session_id":"cli","hook_event_name":"SessionStart","cwd":"C:\\Work\\桌面项目\\"}`, "")
	local(model.Counts{Idle: 1})
	hook(Claude, preToolUse, `{"session_id":"cli","tool_name":"AskUserQuestion"}`, "")
	if snapshot := remote(model.Counts{Waiting: 1}); snapshot.Agents[0].Detail != "等待用户回答" {
		t.Fatalf("Claude Code 提问上报有误，得到 %+v", snapshot)
	}
	hook(Claude, postToolUse, `{"session_id":"cli"}`, "")
	remote(model.Counts{Running: 1})
	hook(Claude, notification, `{"session_id":"cli","notification_type":"elicitation_dialog","message":"确认 sk-test-key"}`, "")
	if snapshot := remote(model.Counts{Waiting: 1}); snapshot.Agents[0].Detail != "确认 [已脱敏]" {
		t.Fatalf("Claude Code 交互通知未脱敏，得到 %+v", snapshot)
	}
	hook(Claude, permissionRequest, `{"session_id":"cli"}`, "")
	hook(Claude, postToolUseFailure, `{"session_id":"cli","tool_name":"Bash"}`, "")
	if snapshot := remote(model.Counts{Running: 1}); len(snapshot.Agents) != 1 || snapshot.Agents[0].Harness != Claude ||
		snapshot.Agents[0].Project != "桌面项目" || snapshot.Agents[0].Detail != "工具 Bash 执行失败" {
		t.Fatalf("Claude Code 工具失败上报有误，得到 %+v", snapshot)
	}
	hook(Claude, stop, `{"session_id":"cli"}`, "")
	hook(Claude, notification, `{"session_id":"cli","notification_type":"idle_prompt"}`, "")
	local(model.Counts{Idle: 1})
	hook(Claude, sessionEnd, `{"session_id":"cli"}`, "")
	remote(model.Counts{})
	for i := 0; i < 14; i++ {
		hook(Codex, sessionStart, fmt.Sprintf(`{"session_id":"idle-%02d","cwd":"/workspace/更多会话"}`, i), "")
	}
	snapshot := remote(model.Counts{Idle: 14})
	if len(snapshot.Agents) != model.MaxAgents || snapshot.State != model.StateIdle {
		t.Fatalf("云端按全部会话计数失败，得到 %+v", snapshot)
	}
	status := local(model.Counts{Idle: 14})
	var table bytes.Buffer
	if len(status.Agents) != model.MaxAgents || WriteStatusTable(&table, status) != nil ||
		!strings.Contains(table.String(), "最近成功上报") || !strings.Contains(table.String(), "更多会话") {
		t.Fatalf("表格或本机状态不符，得到 %s，状态 %+v", table.String(), status)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("本机代理未能及时退出")
	}
	if _, err := os.Lstat(config.SocketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("退出后本机端点未清理，错误 %v", err)
	}
}

func TestReportHeartbeatRetry(t *testing.T) {
	requests := make(chan int, 8)
	var calls atomic.Int32
	base, client := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.Header.Get("Authorization") != "Bearer report-test" {
			t.Error("上报请求的方法或鉴权有误")
		}
		var report model.Report
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil || report.Agents == nil {
			t.Errorf("上报请求 JSON 有误，得到 %+v，错误 %v", report, err)
		}
		code := http.StatusOK
		if calls.Add(1) == 1 {
			code = http.StatusServiceUnavailable
		}
		w.WriteHeader(code)
		requests <- code
	}))
	var logs bytes.Buffer
	d := &daemon{
		config: Config{Token: "report-test", DeviceName: "代理"}, endpoint: base,
		logger: log.New(&logs, "", 0), reportWake: make(chan struct{}, 1), sessions: make(sessionTable),
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { d.runReports(ctx, client, 30*time.Millisecond); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.After(2 * time.Second)
	for index := 0; index < 3; index++ {
		select {
		case code := <-requests:
			want := http.StatusOK
			if index == 0 {
				want = http.StatusServiceUnavailable
			}
			if code != want {
				t.Fatalf("第 %d 次上报得到 %d，期望 %d", index+1, code, want)
			}
		case <-deadline:
			t.Fatal("心跳未在上报失败后继续")
		}
	}
	cancel()
	<-done
	_, _, last := d.snapshot()
	if !strings.Contains(logs.String(), "上报失败") || last.successAt == 0 || strings.Contains(logs.String(), "report-test") {
		t.Fatalf("上报错误未记录，得到 %s", logs.String())
	}
}

func TestReportStatusTransitions(t *testing.T) {
	const secret = "private-report-secret"
	var code atomic.Int32
	base, client := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/home-hub/api/v1/devices/dev/report" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("地址规范化或上报鉴权有误")
		}
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(12 * time.Millisecond)
		w.WriteHeader(int(code.Load()))
		_, _ = io.WriteString(w, secret)
	}))
	var logs bytes.Buffer
	d, err := newDaemon(Config{RelayURL: " " + base + "/home-hub/API/V1//// ", Token: secret, DeviceID: "dev"}, log.New(&logs, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	read := func() StatusSnapshot {
		t.Helper()
		w := httptest.NewRecorder()
		d.receiveStatus(w, httptest.NewRequest(http.MethodGet, "/status", nil))
		var status StatusSnapshot
		var fields map[string]json.RawMessage
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || json.Unmarshal(w.Body.Bytes(), &fields) != nil {
			t.Fatal("状态端点没有返回合法的 JSON 快照")
		}
		for _, key := range []string{"connected", "lastLatencyMs", "lastError", "relayUrl", "lastReportAt"} {
			if fields[key] == nil {
				t.Errorf("快照缺少字段 %s", key)
			}
		}
		var table bytes.Buffer
		if WriteStatusTable(&table, status) != nil || !strings.Contains(table.String(), status.RelayURL) ||
			!strings.Contains(table.String(), status.LastError) || strings.Contains(w.Body.String()+table.String()+logs.String(), secret) {
			t.Fatal("本机状态、日志或表格发生令牌泄露或展示不完整")
		}
		if status.RelayURL != base+"/home-hub" {
			t.Error("状态未使用规范化的中转地址")
		}
		return status
	}
	if initial := read(); initial.Connected || initial.LastLatencyMs != 0 || initial.LastReportAt != 0 || initial.LastError != "" {
		t.Fatal("首次上报前状态有误")
	}
	var lastSuccess int64
	for _, tc := range []struct {
		code int32
		hint string
	}{
		{401, "鉴权失败"}, {200, ""}, {503, "中转服务异常"}, {204, ""},
	} {
		code.Store(tc.code)
		err := d.sendReport(t.Context(), client)
		status := read()
		if status.LastLatencyMs < 5 || status.Connected != (tc.hint == "") || status.Connected != (err == nil) {
			t.Errorf("HTTP %d 的连接状态和耗时有误", tc.code)
		}
		if err != nil {
			if !strings.Contains(status.LastError, tc.hint) || err.Error() != status.LastError || status.LastReportAt != lastSuccess {
				t.Error("上报失败后没有保留最近成功时间或错误提示不符")
			}
		} else {
			if status.LastReportAt == 0 || status.LastError != "" {
				t.Error("恢复连接后仍有旧错误或缺少成功时间")
			}
			lastSuccess = status.LastReportAt
		}
	}
	client.Timeout = 3 * time.Millisecond
	if d.sendReport(t.Context(), client) == nil {
		t.Fatal("未触发超时")
	}
	if status := read(); status.Connected || !strings.Contains(status.LastError, "超时") ||
		status.LastReportAt != lastSuccess || status.LastLatencyMs < 1 {
		t.Error("超时后没有正确更新连接状态")
	}
}

func startTestHTTP(t *testing.T, handler http.Handler) (string, *http.Client) {
	t.Helper()
	base := "http://relay.test"
	client := &http.Client{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	switch {
	case errors.Is(err, os.ErrPermission):
		listener, client = testhttp.Pipe()
	case err != nil:
		t.Fatal(err)
	default:
		base = "http://" + listener.Addr().String()
	}
	client.Timeout = 2 * time.Second
	s := &http.Server{Handler: handler, BaseContext: func(net.Listener) context.Context { return t.Context() }}
	done := make(chan error, 1)
	go func() { done <- s.Serve(listener) }()
	t.Cleanup(func() {
		client.CloseIdleConnections()
		_ = s.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("测试 HTTP 服务退出异常：%v", err)
		}
	})
	return base, client
}

func remoteSnapshot(ctx context.Context, client *http.Client, base, id string) (model.DeviceSnapshot, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/devices/"+url.PathEscape(id), nil)
	if err != nil {
		return model.DeviceSnapshot{}, err
	}
	request.Header.Set("Authorization", "Bearer view-test")
	response, err := client.Do(request)
	if err != nil {
		return model.DeviceSnapshot{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return model.DeviceSnapshot{}, fmt.Errorf("设备详情返回 %d", response.StatusCode)
	}
	var snapshot model.DeviceSnapshot
	err = json.NewDecoder(response.Body).Decode(&snapshot)
	return snapshot, err
}

func await[T any](t *testing.T, sample func() (T, bool)) T {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		value, ok := sample()
		if ok {
			return value
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待状态更新超时，最近状态 %+v", value)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDaemonAntigravityRefresh(t *testing.T) {
	cfg := testAgyConfig(t)
	synctest.Test(t, func(t *testing.T) {
		d, err := newDaemon(cfg, log.New(io.Discard, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		var collections, heartbeats, reports atomic.Int32
		runner := mockAgy(func(ctx context.Context, cmd agyCommand) ([]byte, error) {
			if cmd == agyUsage {
				switch collections.Add(1) {
				case 2:
					// 超过本机服务默认的两秒写超时，且跨过下一次心跳。
					time.Sleep(3 * time.Second)
				case 4:
					<-ctx.Done()
					return nil, ctx.Err()
				}
			}
			return successfulAgy(ctx, cmd)
		})
		d.usage = newAntigravityUsage(d.config, runner)
		remote := &http.Client{Transport: usageTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/devices/work/report":
				heartbeats.Add(1)
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			case "/api/v1/usage/antigravity/report":
				n := reports.Add(1)
				if n == 3 {
					return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(cfg.Token))}, nil
				}
				body := fmt.Sprintf(`{"matched":true,"accountId":"account-%d","recommendedIntervalSeconds":350}`, n)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return nil, errors.New("意外的上报路径")
			}
		})}
		pipe, localHTTP := testhttp.Pipe()
		defer localHTTP.CloseIdleConnections()
		local := &localClient{Client: localHTTP, baseURL: "http://vibe-agent", token: "local-test"}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- d.serve(ctx, &localListener{Listener: pipe, token: local.token}, remote) }()
		defer func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("代理退出错误：%v", err)
				}
			case <-time.After(3 * time.Second):
				t.Error("代理未及时取消采集")
			}
		}()
		synctest.Wait()
		status, err := queryStatus(ctx, local)
		if err != nil || status.Antigravity == nil || status.Antigravity.AccountID != "account-1" ||
			status.Antigravity.NextSyncAt != time.Now().Unix()+350 || !status.Connected {
			t.Fatalf("代理启动后没有立即完成两类上报：%+v，%v", status, err)
		}
		var table bytes.Buffer
		if err := WriteStatusTable(&table, status); err != nil || !strings.Contains(table.String(), "Antigravity 余量同步") ||
			!strings.Contains(table.String(), "dev@example.org") || strings.Contains(table.String(), "future") {
			t.Error("余量状态展示错误或泄露了原始数据")
		}

		sendHook(ctx, local, Event{Harness: Antigravity, SessionID: "session", Name: stop})
		synctest.Wait()
		time.Sleep(24 * time.Second)
		before := heartbeats.Load()
		type result struct {
			status AntigravityStatus
			err    error
		}
		refreshed := make(chan result, 2)
		refresh := func() {
			got, err := refreshAntigravity(ctx, local)
			refreshed <- result{got, err}
		}
		go refresh()
		go refresh()
		synctest.Wait()
		if collections.Load() != 2 {
			t.Fatal("并发手动刷新未绕过冷却或启动了多个 agy")
		}
		during, err := queryStatus(ctx, local)
		if err != nil || during.Antigravity == nil || during.Antigravity.LastAttemptAt != time.Now().Unix() ||
			during.Antigravity.AccountID != "account-1" {
			t.Fatalf("采集期间原状态不可读：%+v，%v", during, err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if heartbeats.Load() != before+1 || reports.Load() != 1 {
			t.Fatal("余量采集阻塞了红绿灯心跳或提前返回")
		}
		for range 2 {
			got := <-refreshed
			if got.err != nil || got.status.AccountID != "account-2" || got.status.LastSuccessAt != time.Now().Unix() ||
				got.status.NextSyncAt != time.Now().Unix()+350 || got.status.LastAttemptAt != time.Now().Unix()-3 {
				t.Fatalf("慢速刷新未返回最新状态：%+v，%v", got.status, got.err)
			}
		}
		last := time.Now().Unix()
		time.Sleep(time.Second)
		failed, err := refreshAntigravity(ctx, local)
		if err != nil || failed.LastSuccessAt != last || !strings.Contains(failed.LastError, "鉴权失败") || strings.Contains(failed.LastError, cfg.Token) {
			t.Fatalf("刷新失败后未保留成功时间或回显了响应正文：%+v，%v", failed, err)
		}
		go refresh()
		synctest.Wait()
		if collections.Load() != 4 {
			t.Fatal("未进入退出前的采集")
		}
	})
}
