package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalEndpointRoundTrip(t *testing.T) {
	endpoint := newLocalEndpoint("127.0.0.1:43152")
	if len(endpoint.Token) != 64 || endpoint.Token == newLocalEndpoint(endpoint.Address).Token {
		t.Fatal("本机端点未生成独立的 32 字节令牌")
	}
	path := filepath.Join(t.TempDir(), "daemon.addr")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := endpoint.write(file); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	file, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoded, err := readLocalEndpoint(file)
	if err != nil || decoded != endpoint {
		t.Fatalf("端点文件写入和读回不一致，错误 %v", err)
	}
}

func TestLocalEndpointRejectsInvalidFile(t *testing.T) {
	valid := newLocalEndpoint("127.0.0.1:65535")
	for name, endpoint := range map[string]localEndpoint{
		"非环回":     {"192.168.1.10:12345", valid.Token},
		"主机名":     {"localhost:42", valid.Token},
		"IPv6":    {"[::1]:42", valid.Token},
		"IPv6括号":  {"[127.0.0.1]:42", valid.Token},
		"零端口":     {"127.0.0.1:0", valid.Token},
		"端口越界":    {"127.0.0.1:65536", valid.Token},
		"协议或路径":   {"127.0.0.1:80/status", valid.Token},
		"令牌过短":    {valid.Address, valid.Token[:62]},
		"令牌过长":    {valid.Address, valid.Token + "ff"},
		"非十六进制令牌": {valid.Address, strings.Repeat("z", 64)},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(endpoint)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := readLocalEndpoint(strings.NewReader(string(data))); err == nil {
				t.Fatal("接受了无效的端点文件")
			}
		})
	}
	for _, raw := range []string{"", "null", `[]`, `{"address":`, strings.Repeat(" ", localEndpointMax+1)} {
		if _, err := readLocalEndpoint(strings.NewReader(raw)); err == nil {
			t.Fatal("接受了损坏或超长的端点文件")
		}
	}
}

func TestLocalEndpointAuthentication(t *testing.T) {
	endpoint := newLocalEndpoint("127.0.0.1:43152")
	client := newLocalClient("http://"+endpoint.Address, endpoint.Token, nil)
	listener := &localListener{token: endpoint.Token}
	handler := listener.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != endpoint.Address || len(r.Header.Values(localTokenHeader)) != 1 {
			t.Error("请求地址或鉴权头不符")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, test := range []struct {
		name   string
		change func(http.Header)
		want   int
	}{
		{"正确", func(http.Header) {}, http.StatusNoContent},
		{"缺少", func(h http.Header) { h.Del(localTokenHeader) }, http.StatusUnauthorized},
		{"错误", func(h http.Header) { h.Set(localTokenHeader, strings.Repeat("z", 64)) }, http.StatusUnauthorized},
		{"重复", func(h http.Header) { h.Add(localTokenHeader, endpoint.Token) }, http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := client.newRequest(t.Context(), http.MethodGet, "/status", nil)
			if err != nil {
				t.Fatal(err)
			}
			test.change(request.Header)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("鉴权返回 HTTP %d，期望 %d", response.Code, test.want)
			}
		})
	}
}
