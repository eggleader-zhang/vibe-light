package testhttp

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// Start 在沙箱禁止绑定端口时，通过内存连接运行相同的 HTTP 处理器。
func Start(t testing.TB, handler http.Handler) (string, *http.Client) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	var client *http.Client
	if errors.Is(err, os.ErrPermission) {
		listener, client = Pipe()
	} else if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	server.Start()
	if client == nil {
		client = server.Client()
	}
	client.Timeout = 5 * time.Second
	t.Cleanup(func() {
		client.CloseIdleConnections()
		server.Close()
	})
	return server.URL, client
}
