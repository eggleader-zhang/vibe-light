package outbound

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"home-hub-cloud/internal/testhttp"
)

type testDial func(context.Context, string, string) (net.Conn, error)

func (d testDial) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return d(ctx, network, address)
}

func TestHTTPProxyAndRouting(t *testing.T) {
	proxyHost, mockClient := testhttp.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "target.invalid" || r.URL.Path != "/ready" ||
			r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("proxy-user:proxy-secret")) {
			t.Error("代理没有收到绝对形式请求或代理认证")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	p, _ := url.Parse(proxyHost)
	proxyURL := "http://proxy-user:proxy-secret@" + p.Host
	if got := RedactProxy(proxyURL); got != proxyHost || strings.Contains(got, "proxy-secret") {
		t.Fatal("代理地址没有脱敏")
	}
	for _, tc := range []struct {
		mode, custom, global, want string
	}{
		{Inherit, "", proxyURL, proxyURL}, {Direct, proxyURL, proxyURL, ""},
		{Custom, "https://example.invalid:8443", proxyURL, "https://example.invalid:8443"},
	} {
		if got, err := Resolve(tc.mode, tc.custom, tc.global); err != nil || got != tc.want {
			t.Fatal("代理路由选择不正确")
		}
	}
	factory := New()
	defer factory.Close()
	if dial := mockClient.Transport.(*http.Transport).DialContext; dial != nil {
		factory.dialer = testDial(dial)
	}
	one, err := factory.Client(Inherit, "", proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	two, err := factory.Client(Custom, proxyURL, "")
	if err != nil || one != two {
		t.Fatal("代理 Transport 没有复用")
	}
	direct, err := factory.Client(Direct, "", proxyURL)
	if err != nil || direct.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("直连使用了代理")
	}
	got, err := factory.TestProxy(t.Context(), proxyURL, "http://target.invalid/ready")
	if err != nil || got.StatusCode != http.StatusNoContent || got.Error != "" || got.LatencyMs < 0 {
		t.Fatalf("测试代理失败，状态 %d，错误 %v", got.StatusCode, err)
	}
	for _, target := range []string{"file:///etc/passwd", "https://user:secret@target.invalid", "https://target.invalid:99999", "http://target.invalid/#private"} {
		got, err := factory.TestProxy(t.Context(), proxyURL, target)
		if !errors.Is(err, ErrTarget) || strings.Contains(got.Error, "secret") {
			t.Fatal("不合规目标应拒绝且错误应脱敏")
		}
	}
	if _, err := ParseProxy("http://user:proxy-secret@host:0"); !errors.Is(err, ErrProxy) {
		t.Fatal("无效代理未拒绝")
	}
}

func TestSOCKS5ResolutionModes(t *testing.T) {
	for _, mode := range []string{"socks5h", "socks5"} {
		t.Run(mode, func(t *testing.T) {
			factory := New()
			defer factory.Close()
			host := "localhost"
			if mode == "socks5h" {
				host = "proxy-resolves.invalid"
			}
			dialed := make(chan struct{})
			factory.dialer = testDial(func(_ context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" || address != "socks.invalid:1080" {
					t.Error("SOCKS 代理上游地址错误")
				}
				client, server := net.Pipe()
				go func() {
					defer close(dialed)
					defer server.Close()
					_ = server.SetDeadline(time.Now().Add(2 * time.Second))
					socksHandshake(t, server, mode, host)
				}()
				return client, nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			got, err := factory.TestProxy(ctx, mode+"://socks.invalid", "http://"+host+"/through")
			if err != nil || got.StatusCode != 200 {
				t.Fatalf("SOCKS 连通性测试失败 %v", err)
			}
			select {
			case <-dialed:
			case <-ctx.Done():
				t.Fatal("SOCKS 模拟连接没有退出")
			}
		})
	}
}

func socksHandshake(t *testing.T, conn net.Conn, mode, host string) {
	t.Helper()
	r := bufio.NewReader(conn)
	var greeting [2]byte
	if _, err := io.ReadFull(r, greeting[:]); err != nil || greeting[0] != 5 {
		t.Error("SOCKS 握手错误")
		return
	}
	if _, err := io.CopyN(io.Discard, r, int64(greeting[1])); err != nil {
		t.Error("SOCKS 鉴权方法读取失败")
		return
	}
	_, _ = conn.Write([]byte{5, 0})
	var request [4]byte
	if _, err := io.ReadFull(r, request[:]); err != nil || request[0] != 5 || request[1] != 1 {
		t.Error("SOCKS CONNECT 请求错误")
		return
	}
	length := 0
	switch request[3] {
	case 1:
		length = 4
	case 4:
		length = 16
	case 3:
		n, err := r.ReadByte()
		if err != nil {
			t.Error("SOCKS 域名长度读取失败")
			return
		}
		length = int(n)
	}
	addr := make([]byte, length+2)
	if _, err := io.ReadFull(r, addr); err != nil || addr[length] != 0 || addr[length+1] != 80 {
		t.Error("SOCKS 目标端口错误")
		return
	}
	if mode == "socks5h" && (request[3] != 3 || string(addr[:length]) != host) {
		t.Error("SOCKS5h 没有让代理解析原域名")
	}
	if mode == "socks5" && (request[3] == 3 || !net.IP(addr[:length]).IsLoopback()) {
		t.Error("SOCKS5 没有在本地解析目标")
	}
	_, _ = conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
	req, err := http.ReadRequest(r)
	if err != nil || req.URL.Path != "/through" {
		t.Error("SOCKS 连接没有收到目标请求")
		return
	}
	_ = req.Body.Close()
	_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
}
