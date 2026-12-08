package providers

import (
	"bytes"
	"context"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"home-hub-cloud/internal/usage/quota"
)

const openCodeClientID = "ai-usage-companion"

var (
	orgIDPattern = regexp.MustCompile(`^(org_|wrk_)[a-zA-Z0-9_-]+$`)
	unsigned     = regexp.MustCompile(`^[0-9]+$`)
)

func ValidOrgID(value string) bool { return len(value) <= 128 && orgIDPattern.MatchString(value) }

type openCode struct {
	adapter
	auth, usage string
}

func newOpenCode(o Options) *openCode {
	e := o.Endpoints[OpenCode]
	usage := withDefault(e.UsageBase, "https://opencode.ai")
	return &openCode{adapter: makeAdapter(Descriptor{OpenCode, "OpenCode Go", OAuthMode, true, quota.Vendor}, o, 64<<10),
		auth: withDefault(e.AuthBase, usage), usage: usage}
}

func (p *openCode) Fetch(ctx context.Context, h *http.Client, c Credentials, save SaveCredential) (quota.Result, error) {
	if c.Token != "" {
		c.AccessToken = c.Token
		c.OrgID = ""
		return p.fetch(ctx, h, c)
	}
	return Refresh(ctx, h, c, save, p.http.now(), 60, p.refresh, p.fetch)
}

func (p *openCode) StartDevice(ctx context.Context, h *http.Client, _ string) (DeviceCode, error) {
	r, err := p.http.postForm(ctx, h, p.auth+"/console/auth/device/code", nil,
		values("client_id", openCodeClientID, "supports_org_scope", "true"))
	if err != nil {
		return DeviceCode{}, err
	}
	if r.code < 200 || r.code >= 300 {
		return DeviceCode{}, p.http.httpError(r, Unauthorized, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return DeviceCode{}, err
	}
	expiry, interval := o.whole(0, "expires_in"), o.whole(5, "interval")
	if expiry < 1 || expiry > 3600 || interval < 1 || interval > 60 || o.text("verification_uri_complete") == "" {
		return DeviceCode{}, failure(InvalidResponse)
	}
	return formDevice(o, p.auth, func(host string) bool { return host == "opencode.ai" }, "/console/device", expiry, interval)
}

func (p *openCode) PollDevice(ctx context.Context, h *http.Client, code DeviceCode) (PollResult, error) {
	r, err := p.http.postForm(ctx, h, p.auth+"/console/auth/device/token", nil,
		values("grant_type", deviceGrant, "device_code", code.Code, "client_id", openCodeClientID))
	if err != nil {
		return PollResult{}, err
	}
	if r.code == http.StatusBadRequest {
		o, _ := decodeObject(r.body)
		if status := oauthPoll(o); status != "" {
			return PollResult{Status: status}, nil
		}
	}
	c, err := p.token(r, "")
	return PollResult{Status: Authorized, Credential: c}, err
}

func (p *openCode) refresh(ctx context.Context, client *http.Client, old Credentials) (Credentials, error) {
	if !ValidOrgID(old.OrgID) {
		return Credentials{}, failure(CredentialMissing)
	}
	r, err := p.http.postForm(ctx, client, p.auth+"/console/auth/device/token", nil,
		values("grant_type", "refresh_token", "refresh_token", old.RefreshToken, "client_id", openCodeClientID))
	if err != nil {
		return Credentials{}, err
	}
	if r.code == 400 {
		o, _ := decodeObject(r.body)
		switch o.text("error") {
		case "invalid_grant", "access_denied", "expired_token":
			return Credentials{}, &Failure{Kind: Unauthorized, HTTPStatus: r.code}
		}
	}
	return p.token(r, old.OrgID)
}

func (p *openCode) token(r response, org string) (Credentials, error) {
	if r.code < 200 || r.code >= 300 {
		return Credentials{}, p.http.httpError(r, Unauthorized, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return Credentials{}, err
	}
	c := tokenFields(o)
	c.OrgID = org
	if _, provided := o["org_id"]; provided {
		c.OrgID = o.text("org_id")
	}
	seconds := o.whole(0, "expires_in")
	if !strings.EqualFold(prefer(o.text("token_type"), "Bearer"), "Bearer") ||
		!ValidOrgID(c.OrgID) || (org != "" && c.OrgID != org) ||
		seconds < 1 || seconds > 31536000 ||
		!validCredential(c.AccessToken) || !validCredential(c.RefreshToken) {
		return Credentials{}, failure(InvalidResponse)
	}
	c.ExpiresAt = p.http.now().Unix() + seconds
	return c, nil
}

func (p *openCode) ListOrgs(ctx context.Context, client *http.Client, c Credentials) ([]Org, error) {
	r, err := p.http.get(ctx, client, p.usage+"/console/api/orgs", bearer(c.AccessToken), false, false)
	if err != nil {
		return nil, err
	}
	if r.code == 401 || r.code == 403 || r.code == 404 || r.code == 405 {
		// 工作区列表可能要求浏览器会话。设备授权已经声明了浏览器选定的工作区。
		return []Org{{ID: c.OrgID}}, nil
	}
	if r.code != 200 {
		return nil, p.http.httpError(r, Forbidden, false)
	}
	var raw []any
	if err := decodeJSON(r.body, &raw); err != nil {
		o, err := decodeObject(r.body)
		raw = o.array("orgs")
		if err != nil || raw == nil {
			return nil, failure(InvalidResponse)
		}
	}
	orgs := make([]Org, 0, len(raw))
	seen := make(map[string]bool)
	for _, item := range raw {
		o := asObject(item)
		id := o.text("id")
		if !ValidOrgID(id) || seen[id] {
			continue
		}
		orgs = append(orgs, Org{ID: id, Name: o.text("name")})
		seen[id] = true
	}
	if !seen[c.OrgID] {
		orgs = append(orgs, Org{ID: c.OrgID})
	}
	return orgs, nil
}

func (p *openCode) fetch(ctx context.Context, client *http.Client, c Credentials) (quota.Result, error) {
	path, forbidden := "/zen/go/v1/usage", Entitlement
	headers := bearer(c.AccessToken)
	console := c.OrgID != ""
	if console {
		path, forbidden = "/console/api/go/status", Reauthorize
		headers.Set("X-Org-Id", c.OrgID)
	}
	r, err := p.http.get(ctx, client, p.usage+path, headers, false, true)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code != 200 {
		return quota.Result{}, p.http.httpError(r, forbidden, false)
	}
	if bytes.Equal(bytes.TrimSpace(r.body), []byte("null")) {
		return quota.Result{}, failure(Entitlement)
	}
	root, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	if _, found := root["access"]; found && root["access"] == nil {
		return quota.Result{}, failure(Entitlement)
	}
	windows, err := openCodeWindows(root)
	if err != nil {
		return quota.Result{}, err
	}
	product := root.text("product")
	plan := map[string]string{"go": "OpenCode Go", "go-plus": "OpenCode Go Plus", "go-teams": "OpenCode Go Teams"}[product]
	if plan == "" {
		plan = "OpenCode Go"
		if product != "" {
			plan = "OpenCode " + product
		}
	}
	result := p.result(plan, product, windows)
	if !console {
		result.Meta.Source = quota.OfficialAPI
	}
	return result, nil
}

func openCodeWindows(root object) ([]quota.Window, error) {
	windows := make([]quota.Window, 0, 3)
	meters := root.obj("access").obj("meters")
	for _, def := range []struct{ id, label, kind, legacy, modern string }{
		{"rolling_5h", "5 小时", "rolling", "rolling", "fiveHour"}, {"weekly", "7 天", "calendar", "weekly", "week"},
		{"monthly", "月限额", "calendar", "monthly", "month"},
	} {
		o := root.obj("usage").obj(def.legacy)
		if meters != nil {
			o = meters.obj(def.modern)
		}
		if o == nil {
			continue
		}
		var ratio *big.Rat
		var limited bool
		if meters != nil {
			used, usedOK := microCents(o.text("usedMicroCents"))
			limit, limitOK := microCents(o.text("limitMicroCents"))
			if !usedOK || !limitOK || limit.Sign() <= 0 {
				return nil, failure(InvalidResponse)
			}
			limited = used.Cmp(limit) >= 0
			ratio = new(big.Rat).SetFrac(used, limit)
			// 先将已用百分比按官方显示精度保留八位小数，再转为基点。
			quantized, _ := quota.ScaledInt(minRatio(ratio), 10_000_000_000, true)
			ratio = big.NewRat(quantized, 10_000_000_000)
		} else {
			percent, err := o.number("percent")
			status := o.text("status")
			if err != nil || percent == nil || percent.Sign() < 0 || percent.Cmp(big.NewRat(100, 1)) > 0 ||
				(status != "ok" && status != "rate-limited") {
				return nil, failure(InvalidResponse)
			}
			ratio = percent.Quo(percent, big.NewRat(100, 1))
			limited = status == "rate-limited" || ratio.Cmp(big.NewRat(1, 1)) >= 0
		}
		var reset *int64
		if value := o.first("resetsAt"); value != nil {
			date, err := time.Parse(time.RFC3339Nano, scalar(value))
			if err != nil || date.Unix() < 0 || date.Unix() > 1<<32-1 {
				return nil, failure(InvalidResponse)
			}
			reset = quota.Ptr(date.Unix())
		}
		if def.id == "rolling_5h" && ratio.Sign() == 0 && !limited {
			reset = nil
		}
		windows = append(windows, quota.PercentWindow(def.id, def.label, def.kind, ratio, reset, limited))
	}
	if len(windows) == 0 {
		return nil, failure(InvalidResponse)
	}
	return windows, nil
}

func microCents(value string) (*big.Int, bool) {
	if len(value) > 128 || !unsigned.MatchString(value) {
		return nil, false
	}
	return new(big.Int).SetString(value, 10)
}

func minRatio(ratio *big.Rat) *big.Rat {
	one := big.NewRat(1, 1)
	if ratio.Cmp(one) > 0 {
		return one
	}
	return ratio
}
