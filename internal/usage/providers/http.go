package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type response struct {
	code   int
	header http.Header
	body   []byte
}

type providerHTTP struct {
	now       func() time.Time
	userAgent string
	limit     int64
	cache     recent[response]
	cooldowns recent[struct{}]
}

func newProviderHTTP(o Options, limit int64) *providerHTTP {
	return &providerHTTP{now: o.Now, userAgent: "EGGLEADER-AI-Subscription-Provider/" + o.Version, limit: limit}
}

func (h *providerHTTP) request(ctx context.Context, client *http.Client, method, target string, headers http.Header, contentType string, body []byte) (response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return response{}, failure(InvalidResponse)
	}
	req.Header = headers.Clone()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set("Accept", "application/json")
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", h.userAgent)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	transport := *client
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := transport.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, failure(Network)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, h.limit+1))
	if err != nil {
		return response{}, failure(Network)
	}
	if int64(len(data)) > h.limit {
		return response{}, failure(InvalidResponse)
	}
	return response{resp.StatusCode, resp.Header, data}, nil
}

func (h *providerHTTP) get(ctx context.Context, client *http.Client, target string, headers http.Header, cooldown, validator bool) (response, error) {
	return h.read(ctx, client, http.MethodGet, target, headers, "", nil, cooldown, validator)
}

func (h *providerHTTP) read(ctx context.Context, client *http.Client, method, target string, headers http.Header, contentType string, body []byte, cooldown, validator bool) (response, error) {
	u, _ := url.Parse(target)
	if u == nil {
		return response{}, failure(InvalidResponse)
	}
	identity := headers.Get("Authorization")
	now := h.now()
	cooldownKey := cacheKey(u.Host, identity)
	if cooldown {
		if _, until, ok := h.cooldowns.get(cooldownKey, now); ok {
			return response{}, &Failure{Kind: Throttled, HTTPStatus: 429, RetryAfter: until.Sub(now)}
		}
	}
	key := cacheKey(method, target, identity, headers.Get("X-Org-Id"), headers.Get("ChatGPT-Account-Id"))
	var previous response
	var found bool
	if validator {
		previous, _, found = h.cache.get(key, now)
		if found {
			headers = headers.Clone()
			if etag := previous.header.Get("ETag"); etag != "" {
				headers.Set("If-None-Match", etag)
			}
			if date := previous.header.Get("Last-Modified"); date != "" {
				headers.Set("If-Modified-Since", date)
			}
		}
	}
	value, err := h.request(ctx, client, method, target, headers, contentType, body)
	if err != nil {
		return response{}, err
	}
	if cooldown && value.code == http.StatusTooManyRequests {
		h.cooldowns.put(cooldownKey, struct{}{}, now.Add(retryAfter(value, now)))
	}
	if validator && value.code == http.StatusNotModified && found {
		return previous, nil
	}
	if validator && value.code == http.StatusOK && (value.header.Get("ETag") != "" || value.header.Get("Last-Modified") != "") {
		h.cache.put(key, value, now.Add(6*time.Hour))
	}
	return value, nil
}

func (h *providerHTTP) postForm(ctx context.Context, client *http.Client, target string, headers http.Header, value url.Values) (response, error) {
	return h.request(ctx, client, http.MethodPost, target, headers, "application/x-www-form-urlencoded", []byte(value.Encode()))
}

func (h *providerHTTP) postJSON(ctx context.Context, client *http.Client, target string, value map[string]string) (response, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return response{}, failure(InvalidResponse)
	}
	return h.request(ctx, client, http.MethodPost, target, nil, "application/json", body)
}

func bearer(value string) http.Header {
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+value)
	return header
}

func values(pairs ...string) url.Values {
	result := make(url.Values, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		result.Set(pairs[i], pairs[i+1])
	}
	return result
}

func retryAfter(r response, now time.Time) time.Duration {
	raw := strings.TrimSpace(r.header.Get("Retry-After"))
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Duration(max(1, min(seconds, 86400))) * time.Second
	}
	if date, err := http.ParseTime(raw); err == nil {
		return max(time.Second, min(date.Sub(now), 24*time.Hour))
	}
	return time.Minute
}

func (h *providerHTTP) httpError(r response, forbidden FailureKind, badRequestAuth bool) error {
	kind := Service
	switch r.code {
	case http.StatusBadRequest:
		if badRequestAuth {
			kind = Unauthorized
		}
	case http.StatusUnauthorized:
		kind = Unauthorized
	case http.StatusForbidden:
		kind = forbidden
	case http.StatusTooManyRequests:
		return &Failure{Kind: Throttled, HTTPStatus: r.code, RetryAfter: retryAfter(r, h.now())}
	}
	return &Failure{Kind: kind, HTTPStatus: r.code}
}

func cacheKey(parts ...string) [32]byte {
	return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
}

type cacheEntry[T any] struct {
	value T
	until time.Time
}

type recent[T any] struct {
	mu      sync.Mutex
	entries map[[32]byte]cacheEntry[T]
}

func (c *recent[T]) get(key [32]byte, now time.Time) (T, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	return entry.value, entry.until, ok && now.Before(entry.until)
}

func (c *recent[T]) put(key [32]byte, value T, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte]cacheEntry[T])
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= 32 {
		var oldestKey [32]byte
		var oldest time.Time
		for key, entry := range c.entries {
			if oldest.IsZero() || entry.until.Before(oldest) {
				oldest, oldestKey = entry.until, key
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = cacheEntry[T]{value, until}
}

func jwt(value string) object {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	claims, _ := decodeObject(payload)
	return claims
}

func verificationURL(raw, base string, allowHost func(string) bool, requiredPath string) (string, error) {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return "", failure(InvalidResponse)
	}
	reference, err := url.Parse(base)
	if err != nil {
		return "", failure(InvalidResponse)
	}
	u = reference.ResolveReference(u)
	injectedOrigin := u.Scheme == reference.Scheme && u.Host == reference.Host
	officialOrigin := u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") && allowHost(u.Hostname())
	if (!injectedOrigin && !officialOrigin) || u.User != nil || u.Fragment != "" ||
		(requiredPath != "" && u.Path != requiredPath) {
		return "", failure(InvalidResponse)
	}
	return u.String(), nil
}

func hostSuffix(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}
