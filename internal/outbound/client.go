package outbound

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const (
	Inherit = "inherit"
	Direct  = "direct"
	Custom  = "custom"
)

var (
	ErrProxy  = errors.New("代理地址无效")
	ErrTarget = errors.New("测试目标必须是合法的 HTTP 或 HTTPS 地址")
)

func ParseProxy(value string) (*url.URL, error) {
	u, err := parseURL(value)
	if err != nil || u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") {
		return nil, ErrProxy
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, ErrProxy
	}
	if u.Port() == "" && (u.Scheme == "socks5" || u.Scheme == "socks5h") {
		u.Host = net.JoinHostPort(u.Hostname(), "1080")
	}
	u.Path, u.RawPath = "", ""
	return u, nil
}

func parseURL(value string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Opaque != "" || u.Hostname() == "" || strings.Contains(u.Hostname(), "%") ||
		u.Fragment != "" || strings.Contains(value, "#") || strings.HasSuffix(u.Host, ":") {
		return nil, ErrTarget
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, ErrTarget
		}
	}
	return u, nil
}

func RedactProxy(value string) string {
	u, err := ParseProxy(value)
	if err != nil {
		return ""
	}
	u.User = nil
	return u.String()
}

func Resolve(mode, accountURL, globalURL string) (string, error) {
	var selected string
	switch mode {
	case "", Inherit:
		selected = globalURL
	case Direct:
		return "", nil
	case Custom:
		if strings.TrimSpace(accountURL) == "" {
			return "", ErrProxy
		}
		selected = accountURL
	default:
		return "", ErrProxy
	}
	if selected == "" {
		return "", nil
	}
	u, err := ParseProxy(selected)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

type cachedClient struct {
	client    *http.Client
	transport *http.Transport
	lastUse   uint64
}

type Clients struct {
	mu       sync.Mutex
	entries  map[string]*cachedClient
	sequence uint64
	closed   bool
	dialer   proxy.ContextDialer
	resolver *net.Resolver
}

func New() *Clients {
	return &Clients{
		entries:  make(map[string]*cachedClient),
		dialer:   &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second},
		resolver: net.DefaultResolver,
	}
}

func (c *Clients) Client(mode, accountURL, globalURL string) (*http.Client, error) {
	selected, err := Resolve(mode, accountURL, globalURL)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("出站客户端已关闭")
	}
	c.sequence++
	if entry := c.entries[selected]; entry != nil {
		entry.lastUse = c.sequence
		return entry.client, nil
	}
	tr := &http.Transport{
		DialContext: c.dialer.DialContext, ForceAttemptHTTP2: true,
		MaxIdleConns: 16, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 16,
		IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second, ExpectContinueTimeout: time.Second,
	}
	if selected != "" {
		u, err := ParseProxy(selected)
		if err != nil {
			return nil, err
		}
		if u.Scheme == "http" || u.Scheme == "https" {
			tr.Proxy = http.ProxyURL(u)
		} else {
			dial, err := c.socks(u)
			if err != nil {
				return nil, err
			}
			tr.DialContext = dial
		}
	}
	client := &http.Client{
		Timeout: 30 * time.Second, Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if len(c.entries) == 32 {
		var oldestKey string
		var oldest uint64 = c.sequence
		for key, entry := range c.entries {
			if entry.lastUse < oldest {
				oldest, oldestKey = entry.lastUse, key
			}
		}
		c.entries[oldestKey].transport.CloseIdleConnections()
		delete(c.entries, oldestKey)
	}
	c.entries[selected] = &cachedClient{client: client, transport: tr, lastUse: c.sequence}
	return client, nil
}

type forwardDialer struct{ proxy.ContextDialer }

func (d forwardDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (c *Clients) socks(u *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	var credentials *proxy.Auth
	if u.User != nil {
		password, _ := u.User.Password()
		credentials = &proxy.Auth{User: u.User.Username(), Password: password}
	}
	dialer, err := proxy.SOCKS5("tcp", u.Host, credentials, forwardDialer{c.dialer})
	if err != nil {
		return nil, ErrProxy
	}
	contextDialer, ok := dialer.(proxy.ContextDialer)
	if !ok {
		return nil, ErrProxy
	}
	if u.Scheme == "socks5h" {
		return contextDialer.DialContext, nil
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, ErrTarget
		}
		if net.ParseIP(host) != nil {
			return contextDialer.DialContext(ctx, network, address)
		}
		ips, err := c.resolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, errors.New("本地 DNS 解析失败")
		}
		for _, ip := range ips {
			conn, err := contextDialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, errors.New("SOCKS5 连接失败")
	}, nil
}

func (c *Clients) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, entry := range c.entries {
		entry.transport.CloseIdleConnections()
	}
	clear(c.entries)
}

type ProxyTestResult struct {
	LatencyMs  int64  `json:"latencyMs"`
	StatusCode int    `json:"statusCode"`
	Error      string `json:"error,omitempty"`
}

func TestProxy(ctx context.Context, proxyURL, targetURL string) (ProxyTestResult, error) {
	clients := New()
	defer clients.Close()
	return clients.TestProxy(ctx, proxyURL, targetURL)
}

func (c *Clients) TestProxy(ctx context.Context, proxyURL, targetURL string) (ProxyTestResult, error) {
	target, err := parseURL(targetURL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.User != nil {
		return ProxyTestResult{Error: ErrTarget.Error()}, ErrTarget
	}
	client, err := c.Client(Inherit, "", proxyURL)
	if err != nil {
		return ProxyTestResult{Error: err.Error()}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return ProxyTestResult{Error: ErrTarget.Error()}, ErrTarget
	}
	start := time.Now()
	resp, err := client.Do(req)
	result := ProxyTestResult{LatencyMs: time.Since(start).Milliseconds()}
	if err != nil {
		result.Error = "连接测试目标失败"
		return result, errors.New(result.Error)
	}
	defer resp.Body.Close()
	result.StatusCode = resp.StatusCode
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return result, nil
}
