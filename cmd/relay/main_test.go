package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type healthTransport func(*http.Request) (*http.Response, error)

func (f healthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestHealthcheck(t *testing.T) {
	t.Setenv("PORT", "8093")
	t.Setenv("VIBE_TOKEN", "")
	t.Setenv("VIBE_INGEST_TOKEN", "")
	t.Setenv("VIBE_VIEW_TOKEN", "")
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, code := range []int{http.StatusOK, http.StatusServiceUnavailable, http.StatusTemporaryRedirect} {
		calls := 0
		http.DefaultTransport = healthTransport(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Method != http.MethodGet || request.URL.String() != "http://127.0.0.1:8093/healthz" || request.Header.Get("Authorization") != "" {
				t.Errorf("自检请求不符，得到 %s %s", request.Method, request.URL)
			}
			return &http.Response{
				StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)),
				Header: http.Header{"Location": []string{"/redirect"}},
			}, nil
		})
		if err := healthcheck(); (err == nil) != (code == http.StatusOK) || calls != 1 {
			t.Fatalf("自检收到 %d，错误 %v，请求次数 %d", code, err, calls)
		}
	}
}
