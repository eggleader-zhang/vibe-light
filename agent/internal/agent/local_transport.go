package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
)

type localListener struct {
	net.Listener
	token     string
	cleanup   func() error
	closeOnce sync.Once
	closeErr  error
}

func (l *localListener) Close() error {
	l.closeOnce.Do(func() {
		l.closeErr = l.Listener.Close()
		if l.cleanup != nil {
			l.closeErr = errors.Join(l.closeErr, l.cleanup())
		}
	})
	return l.closeErr
}

func (l *localListener) handler(next http.Handler) http.Handler {
	if l.token == "" {
		return next
	}
	return requireLocalToken(l.token, next)
}

type localClient struct {
	*http.Client
	baseURL string
	token   string
}

func newLocalClient(baseURL, token string, dial func(context.Context, string, string) (net.Conn, error)) *localClient {
	return &localClient{
		baseURL: baseURL, token: token,
		Client: &http.Client{
			Transport: &http.Transport{DisableKeepAlives: true, DialContext: dial},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *localClient) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err == nil && c.token != "" {
		req.Header.Set(localTokenHeader, c.token)
	}
	return req, err
}
