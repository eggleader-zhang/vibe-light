package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"home-hub-cloud/agent/internal/agent"
	"home-hub-cloud/agent/internal/model"
	"home-hub-cloud/agent/internal/testhttp"
)

const (
	savedSecret = "sidecar-private-fixture"
	newSecret   = "sidecar-replacement-fixture"
)

func sidecarHome(t *testing.T) string {
	t.Helper()
	home := isolatedAgentHome(t)
	for _, key := range []string{"VIBE_TOKEN", "VIBE_RELAY_URL", "VIBE_DEVICE_ID", "VIBE_DEVICE_NAME", "VIBE_DSH_SESSIONS_DIR", "DSH_HOME"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// 同时检查标准输出、标准错误以及最终会写入标准错误的命令返回值。
func runSidecar(t *testing.T, input string, wantErr bool, args ...string) []byte {
	t.Helper()
	var output, stderr bytes.Buffer
	err := run(args, strings.NewReader(input), &output, &stderr)
	all := output.String() + stderr.String()
	if err != nil {
		all += err.Error()
	}
	if strings.Contains(all, savedSecret) || strings.Contains(all, newSecret) {
		t.Fatal("命令输出或返回错误泄露了令牌")
	}
	if (err != nil) != wantErr || !wantErr && stderr.Len() != 0 {
		t.Fatalf("命令 %s 的退出状态或标准错误不符，错误 %v", args[0], err)
	}
	if !wantErr && !json.Valid(output.Bytes()) {
		t.Fatalf("命令 %s 没有返回单个 JSON 值", args[0])
	}
	return output.Bytes()
}

func TestConfigSaveCommand(t *testing.T) {
	home := sidecarHome(t)
	path := filepath.Join(home, "settings", "agent.json")
	args := []string{"config-save", "--config", path, "--stdin-json"}
	save := func(input string) agent.ConfigSummary {
		t.Helper()
		data := runSidecar(t, input, false, args...)
		var result struct {
			OK bool `json:"ok"`
			agent.ConfigSummary
		}
		if err := json.Unmarshal(data, &result); err != nil || !result.OK || result.ConfigPath != path || bytes.Contains(data, []byte(`"token":`)) {
			t.Fatal("保存未返回脱敏的配置摘要")
		}
		return result.ConfigSummary
	}
	checkFile := func(token, id, name, relay string) {
		t.Helper()
		data, err := os.ReadFile(path)
		var cfg agent.Config
		if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Token != token || cfg.DeviceID != id ||
			cfg.DeviceName != name || cfg.RelayURL != relay || cfg.SocketPath != "agent.sock" || cfg.DSHSessionsDir != "off" {
			t.Fatal("保存的配置缺少已有字段或未使用显式更新")
		}
	}
	first := save(`{"relayUrl":"  https://relay.example/home-hub/API/V1/// ","token":"` + savedSecret + `","deviceId":"id","deviceName":"旧名","socketPath":"agent.sock","dshSessionsDir":"off"}`)
	if first.RelayURL != "https://relay.example/home-hub" || !first.HasToken || first.DeviceID != "id" ||
		first.DeviceName != "旧名" || first.SocketPath != "agent.sock" || first.DSHSessionsDir != "off" {
		t.Fatal("保存后摘要有误")
	}
	checkFile(savedSecret, "id", "旧名", first.RelayURL)
	t.Setenv("VIBE_TOKEN", newSecret)
	t.Setenv("VIBE_SOCKET_PATH", "environment.sock")
	if next := save(`{"deviceName":"新名","deviceId":"id-2","relayUrl":"http://localhost:8080/api/v1"}`); !next.HasToken {
		t.Fatal("增量保存丢失令牌")
	}
	checkFile(savedSecret, "id-2", "新名", "http://localhost:8080")
	save(`{"token":"` + newSecret + `"}`)
	checkFile(newSecret, "id-2", "新名", "http://localhost:8080")
	for _, input := range []string{
		"", "null", "[]", `{}{}`, `{"token":42}`, `{"token":"` + savedSecret + `"`,
		`{"relayUrl":"https://user:` + savedSecret + `@host"}`,
		`{"relayUrl":"https://host/?token=` + savedSecret + `"}`,
	} {
		data := runSidecar(t, input, true, args...)
		if !json.Valid(data) || !bytes.Contains(data, []byte(`"ok":false`)) {
			t.Fatal("配置保存失败时没有结构化错误")
		}
		checkFile(newSecret, "id-2", "新名", "http://localhost:8080")
	}
	runSidecar(t, "", true, "config-save", "--config", path)
	if last := save(`{"token":"","relayUrl":""}`); last.HasToken || last.RelayURL != "" {
		t.Fatal("未清除显式置空的配置项")
	}
	checkFile("", "id-2", "新名", "")
}

func TestConfigSavePreservesExtensions(t *testing.T) {
	home := sidecarHome(t)
	path := filepath.Join(home, "agent.json")
	original := `{"Token":"` + savedSecret + `","future":{"value":9007199254740993}}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	input := `{"token":"` + newSecret + `","deviceName":"误粘贴 ` + newSecret + `","relayUrl":"https://example.org/` + newSecret + `"}`
	runSidecar(t, input, false, "config-save", "--stdin-json", "--config", path)
	runSidecar(t, "", false, "inspect", "--config", path)
	fields := assertFields(t, readFixture(t, path), "future", "token")
	if fields["Token"] != nil || !bytes.Contains(fields["future"], []byte("9007199254740993")) ||
		string(fields["token"]) != `"`+newSecret+`"` {
		t.Fatal("扩展字段丢失或遗留旧令牌的别名")
	}
	withProbeTransport(t, probeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+newSecret {
			t.Error("脱敏影响了请求鉴权")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(body, []byte(newSecret)) {
			t.Error("探测正文泄露了设备名称中误粘贴的令牌")
		}
		return nil, errors.New("网络异常")
	}))
	probeResult(t, "", "test-connection", "--config", path)
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func withProbeTransport(t *testing.T, transport http.RoundTripper) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = previous })
}

func probeResult(t *testing.T, input string, args ...string) agent.ConnectionResult {
	t.Helper()
	data := runSidecar(t, input, false, args...)
	var result agent.ConnectionResult
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &result) != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 6 {
		t.Fatal("探测未返回完整的结构化结果")
	}
	for _, key := range []string{"ok", "normalizedRelayUrl", "endpoint", "statusCode", "latencyMs", "error"} {
		if fields[key] == nil {
			t.Errorf("探测结果缺少 %s", key)
		}
	}
	return result
}

func TestConnectionCommand(t *testing.T) {
	home := sidecarHome(t)
	path := filepath.Join(home, "agent.json")
	const id = "测试设备 1?#%"
	wantPath := "/home-hub/api/v1/devices/" + url.PathEscape(id) + "/report"
	for _, tc := range []struct {
		code int
		hint string
	}{
		{200, ""}, {204, ""}, {401, "设备令牌"}, {403, "鉴权失败"}, {301, "重定向"},
		{307, "反向代理"}, {404, "/home-hub"}, {429, "上报请求被拒绝"}, {503, "中转服务异常"},
	} {
		t.Run(http.StatusText(tc.code), func(t *testing.T) {
			var calls atomic.Int32
			base, client := testhttp.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if r.Method != http.MethodPut || r.URL.EscapedPath() != wantPath || r.Header.Get("Content-Type") != "application/json" {
					t.Error("探测请求方法、路径或内容类型有误")
				}
				wantToken := savedSecret
				if n == 3 {
					wantToken = newSecret
				}
				if r.Header.Get("Authorization") != "Bearer "+wantToken {
					t.Error("未采用预期的鉴权令牌")
				}
				payload, err := io.ReadAll(r.Body)
				var report model.Report
				if err != nil || json.Unmarshal(payload, &report) != nil || report.DeviceName != "测试机" || report.Agents == nil ||
					len(report.Agents) != 0 || bytes.Contains(payload, []byte(wantToken)) {
					t.Error("上报体无效或包含令牌")
				}
				time.Sleep(5 * time.Millisecond)
				w.Header().Set("Location", "/redirect/"+savedSecret)
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, savedSecret)
			}))
			withProbeTransport(t, client.Transport)
			cfg := agent.DefaultConfig()
			cfg.RelayURL, cfg.Token, cfg.DeviceID, cfg.DeviceName = base+"/home-hub", savedSecret, id, "测试机"
			if err := agent.SaveConfig(path, cfg); err != nil {
				t.Fatal(err)
			}
			results := []agent.ConnectionResult{
				probeResult(t, "不应读取", "--config", path, "test-connection"),
				probeResult(t, `{"relayUrl":" `+base+`/home-hub/API/V1//// "}`, "test-connection", "--stdin-json", "--config", path),
				probeResult(t, `{"deviceName":"测试机","token":"`+newSecret+`"}`, "test-connection", "--config", path, "--stdin-json"),
			}
			for _, result := range results {
				if result.OK != (tc.hint == "") || result.NormalizedRelayURL != cfg.RelayURL || result.Endpoint != base+wantPath ||
					result.StatusCode != tc.code || result.LatencyMs < 1 || !strings.Contains(result.Error, tc.hint) || result.OK && result.Error != "" {
					t.Errorf("HTTP %d 探测结果错误：%+v", tc.code, result)
				}
			}
			if calls.Load() != int32(len(results)) {
				t.Error("探测重复请求或跟随了重定向")
			}
			if after, err := agent.LoadConfig(path); err != nil || after != cfg {
				t.Error("探测修改了原始配置")
			}
		})
	}
}

func TestConnectionErrors(t *testing.T) {
	home := sidecarHome(t)
	path := filepath.Join(home, "missing.json")
	args := []string{"test-connection", "--config", path, "--stdin-json"}
	for _, tc := range []struct{ input, hint string }{
		{`{"token":"` + savedSecret + `","relayUrl":"https://user:` + savedSecret + `@relay.example"}`, "relayUrl"},
		{`{"relayUrl":"https://relay.example/?token=` + savedSecret + `"}`, "relayUrl"},
		{`{"relayUrl":"https://relay.example","deviceId":"../test"}`, "deviceId"},
		{`{"token":""}`, "令牌"},
		{`{"token":"` + savedSecret + `"`, "JSON"},
	} {
		result := probeResult(t, tc.input, args...)
		if result.OK || result.StatusCode != 0 || !strings.Contains(result.Error, tc.hint) {
			t.Error("无效输入的探测结果缺少中文提示")
		}
	}
	for _, tc := range []struct {
		err  error
		hint string
	}{
		{errors.New("远程错误 " + savedSecret), "网络"},
		{context.DeadlineExceeded, "超时"},
	} {
		t.Run(tc.hint, func(t *testing.T) {
			withProbeTransport(t, probeTransport(func(r *http.Request) (*http.Response, error) {
				deadline, ok := r.Context().Deadline()
				if !ok || time.Until(deadline) < 5*time.Second || time.Until(deadline) > 6*time.Second {
					t.Error("探测未设置 6 秒超时")
				}
				return nil, tc.err
			}))
			result := probeResult(t, `{"relayUrl":"http://relay.example","token":"`+savedSecret+`"}`, args...)
			if result.OK || result.StatusCode != 0 || result.LatencyMs < 0 || !strings.Contains(result.Error, tc.hint) {
				t.Error("网络错误未正确转换为中文排错提示")
			}
		})
	}
}
