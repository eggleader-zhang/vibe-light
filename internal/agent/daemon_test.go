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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"home-hub-cloud/internal/model"
	"home-hub-cloud/internal/relay"
	"home-hub-cloud/internal/testhttp"
)

func TestDaemonRelay(t *testing.T) {
	base, remoteClient := startTestHTTP(t, relay.New(relay.Config{
		IngestToken: "ingest-test", ViewToken: "view-test", DeviceTTL: time.Minute, SSEHeartbeat: time.Second,
	}).Handler())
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

	if snapshot := local(model.Counts{}); snapshot.State != model.StateIdle || snapshot.Agents == nil || snapshot.DeviceName != "开发机 甲" {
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
	hook(ZCode, "", `{"event":"SessionStart","workspace":"C:\\Work\\桌面项目\\"}`, "")
	local(model.Counts{Idle: 1})
	hook(ZCode, permissionRequest, `{"workspacePath":"c:/work/桌面项目"}`, "")
	hook(ZCode, postToolUseFailure, `{"cwd":"C:\\Work\\桌面项目","toolCall":{"name":"Bash"}}`, "")
	if snapshot := remote(model.Counts{Running: 1}); len(snapshot.Agents) != 1 || snapshot.Agents[0].Harness != ZCode ||
		snapshot.Agents[0].Project != "桌面项目" || snapshot.Agents[0].Detail != "工具 Bash 执行失败" {
		t.Fatalf("ZCode 回退会话上报有误，得到 %+v", snapshot)
	}
	hook(ZCode, "", `{"hookEventName":"Stop","workspacePaths":["C:/Work/桌面项目/"]}`, "")
	local(model.Counts{Idle: 1})
	hook(ZCode, sessionEnd, `{"cwd":"C:/Work/桌面项目"}`, "")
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
	_, _, lastReportAt := d.snapshot()
	if !strings.Contains(logs.String(), "上报失败") || lastReportAt == 0 {
		t.Fatalf("上报错误未记录，得到 %s", logs.String())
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
