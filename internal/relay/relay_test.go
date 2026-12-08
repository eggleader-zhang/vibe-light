package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"home-hub-cloud/internal/model"
	"home-hub-cloud/internal/testhttp"
)

func TestConfig(t *testing.T) {
	for _, test := range []struct {
		name string
		env  map[string]string
		want Config
	}{
		{"共用", map[string]string{"VIBE_TOKEN": "shared"}, Config{"8080", "shared", "shared", 75 * time.Second, 25 * time.Second}},
		{"双密钥", map[string]string{"VIBE_INGEST_TOKEN": "in", "VIBE_VIEW_TOKEN": "out", "PORT": "8081", "DEVICE_TTL_SECONDS": "60", "SSE_HEARTBEAT_SECONDS": "12"}, Config{"8081", "in", "out", 60 * time.Second, 12 * time.Second}},
		{"上报覆盖", map[string]string{"VIBE_TOKEN": "shared", "VIBE_INGEST_TOKEN": "in"}, Config{"8080", "in", "shared", 75 * time.Second, 25 * time.Second}},
		{"查看覆盖", map[string]string{"VIBE_TOKEN": "shared", "VIBE_VIEW_TOKEN": "out"}, Config{"8080", "shared", "out", 75 * time.Second, 25 * time.Second}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := loadConfig(func(name string) string { return test.env[name] })
			if err != nil || got != test.want {
				t.Fatalf("配置得到 %+v，错误 %v", got, err)
			}
		})
	}
	for _, env := range []map[string]string{
		{}, {"VIBE_INGEST_TOKEN": "only"}, {"VIBE_VIEW_TOKEN": "only"},
		{"VIBE_TOKEN": "token", "PORT": "65536"}, {"VIBE_TOKEN": "token", "DEVICE_TTL_SECONDS": "0"},
		{"VIBE_TOKEN": "token", "SSE_HEARTBEAT_SECONDS": "9999999999"},
	} {
		if _, err := loadConfig(func(name string) string { return env[name] }); err == nil {
			t.Errorf("配置应报错，得到 %v", env)
		}
	}
}

func TestAPI(t *testing.T) {
	s := New(testConfig())
	handler := s.Handler()
	list := "/api/v1/devices"
	report := list + "/mac/report"
	for _, test := range []struct {
		method, path, token, input string
		code                       int
	}{
		{http.MethodGet, "/healthz", "", "", http.StatusOK},
		{http.MethodGet, list, "", "", http.StatusUnauthorized},
		{http.MethodGet, list, "in", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/stream/devices/mac", "in", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/unknown", "", "", http.StatusUnauthorized},
		{http.MethodGet, list + "/missing", "out", "", http.StatusNotFound},
		{http.MethodPut, report, "out", `{}`, http.StatusUnauthorized},
		{http.MethodPost, list, "out", "", http.StatusMethodNotAllowed},
		{http.MethodPut, report, "in", `{} {}`, http.StatusBadRequest},
		{http.MethodPut, report, "in", `null`, http.StatusBadRequest},
		{http.MethodPut, list + "/foo%2Fbar/report", "in", `{}`, http.StatusBadRequest},
		{http.MethodPut, report, "in", strings.Repeat(" ", model.MaxReportBytes) + "{}", http.StatusRequestEntityTooLarge},
	} {
		response := call(t, handler, test.method, test.path, test.token, strings.NewReader(test.input), test.code)
		if !json.Valid(response.Body.Bytes()) {
			t.Errorf("%s %s 没有返回 JSON，得到 %q", test.method, test.path, response.Body.String())
		}
	}
	response := call(t, handler, http.MethodGet, list, "out", nil, http.StatusOK)
	if !strings.Contains(response.Body.String(), `"devices":[]`) {
		t.Fatalf("空列表得到 %s", response.Body.String())
	}

	agents := []model.Agent{
		{SessionID: "late", Harness: "codex", State: model.StateWaitingInput, UpdatedAt: 5},
		{SessionID: "first", Harness: "codex", State: model.StateWaitingInput, UpdatedAt: 5, Project: " 终端\n项目 ", Title: "中文\x00标题", Detail: strings.Repeat("详细", model.MaxDetail)},
		{SessionID: "excluded", State: model.StateOffline},
	}
	for i := 0; i < 13; i++ {
		agents = append(agents, model.Agent{SessionID: fmt.Sprintf("agent-%02d", i), State: model.StateRunning, UpdatedAt: int64(i)})
	}
	body, err := json.Marshal(model.Report{DeviceName: " 开发\x7f机\t甲 ", Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	response = call(t, handler, http.MethodPut, report, "in", bytes.NewReader(body), http.StatusOK)
	var ack struct {
		OK         bool  `json:"ok"`
		ServerTime int64 `json:"serverTime"`
	}
	decode(t, response.Body.Bytes(), &ack)
	if !ack.OK || ack.ServerTime < time.Now().Unix()-2 || ack.ServerTime > time.Now().Unix() {
		t.Fatalf("上报确认有误，得到 %+v", ack)
	}
	response = call(t, handler, http.MethodGet, list+"/mac", "out", nil, http.StatusOK)
	var detail model.DeviceSnapshot
	decode(t, response.Body.Bytes(), &detail)
	if detail.DeviceName != "开发机 甲" || detail.DeviceID != "mac" || !detail.Online || detail.State != model.StateWaitingInput ||
		detail.Counts != (model.Counts{Waiting: 2, Running: 13}) || detail.UpdatedAt != ack.ServerTime || len(detail.Agents) != model.MaxAgents {
		t.Fatalf("设备详情有误，得到 %+v", detail)
	}
	first := detail.Agents[0]
	if first.SessionID != "first" || first.Project != "终端 项目" || first.Title != "中文标题" ||
		!utf8.ValidString(first.Detail) || utf8.RuneCountInString(first.Detail) != model.MaxDetail || detail.Agents[2].SessionID != "agent-12" {
		t.Fatalf("会话内容或顺序有误，得到 %+v", detail.Agents)
	}
	call(t, handler, http.MethodPut, list+"/idle/report", "in", strings.NewReader(`{"deviceName":"空闲机"}`), http.StatusOK)
	response = call(t, handler, http.MethodGet, list, "out", nil, http.StatusOK)
	var snapshot model.ListSnapshot
	decode(t, response.Body.Bytes(), &snapshot)
	if len(snapshot.Devices) != 2 || snapshot.Devices[0] != detail.DeviceSummary || snapshot.Devices[1].State != model.StateIdle || strings.Contains(response.Body.String(), `"agents"`) {
		t.Fatalf("设备列表有误，得到 %s", response.Body.String())
	}
	response = call(t, handler, http.MethodGet, list+"/idle", "out", nil, http.StatusOK)
	if !strings.Contains(response.Body.String(), `"agents":[]`) {
		t.Fatalf("空会话列表得到 %s", response.Body.String())
	}
}

func TestStreamsSweepAndShutdown(t *testing.T) {
	config := testConfig()
	config.DeviceTTL = 100 * time.Millisecond
	config.SSEHeartbeat = 40 * time.Millisecond
	s := New(config)
	base := "http://relay.test"
	client := &http.Client{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	switch {
	case errors.Is(err, os.ErrPermission):
		t.Log("执行环境禁止绑定回环端口，改用内存连接验证 HTTP 和 SSE")
		listener, client = testhttp.Pipe()
	case err != nil:
		t.Fatal(err)
	default:
		base = "http://" + listener.Addr().String()
	}
	client.Timeout = 9 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	defer client.CloseIdleConnections()

	global, closeGlobal := watch(t, client, base+"/api/v1/stream/devices")
	defer closeGlobal()
	device, closeDevice := watch(t, client, base+"/api/v1/stream/devices/mac")
	defer closeDevice()
	var list model.ListSnapshot
	var detail model.DeviceSnapshot
	nextSnapshot(t, global, &list)
	nextSnapshot(t, device, &detail)
	if list.Devices == nil || len(list.Devices) != 0 || detail.DeviceID != "mac" || detail.Online || detail.State != model.StateOffline ||
		detail.UpdatedAt != 0 || detail.Counts != (model.Counts{}) || detail.Agents == nil || len(detail.Agents) != 0 {
		t.Fatalf("初始快照有误，列表 %+v，设备 %+v", list, detail)
	}
	if frame := nextFrame(t, device); frame != ": ping\n\n" {
		t.Fatalf("空闲心跳有误，得到 %q", frame)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/api/v1/devices/mac/report",
		strings.NewReader(`{"deviceName":"云端测试机","agents":[{"sessionId":"active","state":"running"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer in")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("上报返回 %d", response.StatusCode)
	}
	nextSnapshot(t, global, &list)
	nextSnapshot(t, device, &detail)
	if len(list.Devices) != 1 || list.Devices[0] != detail.DeviceSummary || detail.DeviceName != "云端测试机" ||
		!detail.Online || detail.State != model.StateRunning || len(detail.Agents) != 1 {
		t.Fatalf("上报后 SSE 快照有误，列表 %+v，设备 %+v", list, detail)
	}
	updatedAt := detail.UpdatedAt
	// 两条连接都持续读取，内存连接和真实慢订阅者一样会产生背压。
	for list.Devices[0].Online || detail.Online {
		if list.Devices[0].Online {
			readSnapshot(t, global, &list)
			if len(list.Devices) != 1 {
				t.Fatalf("等待离线时列表有误，得到 %+v", list)
			}
		}
		if detail.Online {
			readSnapshot(t, device, &detail)
		}
	}
	if len(list.Devices) != 1 || list.Devices[0] != detail.DeviceSummary || detail.Online || detail.State != model.StateOffline ||
		detail.Counts != (model.Counts{}) || detail.Agents == nil || len(detail.Agents) != 0 || detail.UpdatedAt != updatedAt {
		t.Fatalf("离线 SSE 快照有误，列表 %+v，设备 %+v", list, detail)
	}

	closeDevice()
	deadline := time.Now().Add(time.Second)
	for subscribers(s.store, "mac") != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if subscribers(s.store, "mac") != 0 || subscribers(s.store, "") != 1 {
		t.Fatal("断开单设备连接后订阅清理有误")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil || subscribers(s.store, "") != 0 {
			t.Fatalf("带订阅的中转服务关闭异常，错误 %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("中转服务未能及时关闭长连接")
	}
}

func TestCoalescedUpdates(t *testing.T) {
	s := newStore()
	global, closeGlobal := s.subscribe("")
	defer closeGlobal()
	selected, closeSelected := s.subscribe("selected")
	other, closeOther := s.subscribe("other")
	defer closeOther()
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for j := 0; j < 60; j++ {
				s.report("selected", model.Report{DeviceName: "设备"})
				_ = s.list()
			}
		}()
	}
	done := make(chan struct{})
	go func() { group.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("落后的订阅者阻塞了上报")
	}
	if len(global) != 1 || len(selected) != 1 || len(other) != 0 {
		t.Fatalf("订阅队列积压异常，得到 %d、%d、%d", len(global), len(selected), len(other))
	}
	<-global
	<-selected
	s.expire(time.Now().Add(time.Minute), time.Second)
	if len(global) != 1 || len(selected) != 1 || len(other) != 0 {
		t.Fatal("离线通知未正确发送")
	}
	closeSelected()
	s.report("selected", model.Report{DeviceName: "恢复"})
	snapshot, found := s.detail("selected")
	if !found || !snapshot.Online || snapshot.State != model.StateIdle || snapshot.DeviceName != "恢复" || subscribers(s, "selected") != 0 {
		t.Fatalf("重新上线异常，得到 %+v", snapshot)
	}
}

func testConfig() Config {
	return Config{IngestToken: "in", ViewToken: "out", DeviceTTL: time.Minute, SSEHeartbeat: time.Second}
}

func call(t *testing.T, handler http.Handler, method, path, token string, body io.Reader, code int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, body)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != code {
		t.Fatalf("%s %s 返回 %d，期望 %d，响应 %s", method, path, response.Code, code, response.Body.String())
	}
	return response
}

func subscribers(s *store, id string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subscribers[id])
}

func watch(t *testing.T, client *http.Client, endpoint string) (*bufio.Reader, func()) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer out")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func() { response.Body.Close() }
	t.Cleanup(cleanup)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("SSE 返回 %d", response.StatusCode)
	}
	for key, want := range map[string]string{
		"Content-Type": "text/event-stream; charset=utf-8", "Cache-Control": "no-cache",
		"Connection": "keep-alive", "X-Accel-Buffering": "no",
	} {
		if got := response.Header.Get(key); got != want {
			t.Fatalf("SSE %s 得到 %q，期望 %q", key, got, want)
		}
	}
	return bufio.NewReader(response.Body), cleanup
}

func nextFrame(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var frame strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		frame.WriteString(line)
		if line == "\n" {
			return frame.String()
		}
	}
}

func nextSnapshot(t *testing.T, reader *bufio.Reader, destination any) {
	t.Helper()
	for !readSnapshot(t, reader, destination) {
	}
}

func readSnapshot(t *testing.T, reader *bufio.Reader, destination any) bool {
	t.Helper()
	frame := nextFrame(t, reader)
	if frame == ": ping\n\n" {
		return false
	}
	data, found := strings.CutPrefix(frame, "event: snapshot\ndata: ")
	if !found {
		t.Fatalf("快照帧无效，得到 %q", frame)
	}
	decode(t, []byte(data), destination)
	return true
}

func decode(t *testing.T, data []byte, destination any) {
	t.Helper()
	if err := json.Unmarshal(data, destination); err != nil {
		t.Fatalf("解析 JSON 失败：%v\n%s", err, data)
	}
}
