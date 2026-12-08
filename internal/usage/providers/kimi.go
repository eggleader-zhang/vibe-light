package providers

import (
	"context"
	"math/big"
	"net/http"
	"strings"
	"time"

	"home-hub-cloud/internal/usage/quota"
)

const kimiClientID = "17e5f671-d194-4dfb-9706-5516cb48c098"

type kimi struct {
	adapter
	endpoints Endpoints
	headers   http.Header
	profiles  recent[string]
}

func newKimi(o Options) *kimi {
	headers := make(http.Header)
	headers.Set("User-Agent", "AI-Usage-Companion-Android/"+o.Version)
	headers.Set("X-Msh-Platform", "ai_usage_companion_android")
	headers.Set("X-Msh-Version", o.Version)
	headers.Set("X-Msh-Device-Id", o.KimiDeviceID)
	headers.Set("X-Msh-Device-Name", "Android")
	headers.Set("X-Msh-Device-Model", "Android")
	headers.Set("X-Msh-Os-Version", "15")
	e := o.Endpoints[Kimi]
	return &kimi{adapter: makeAdapter(Descriptor{Kimi, "Kimi Coding Plan", OAuthMode, true, quota.Vendor}, o, 256<<10),
		endpoints: Endpoints{
			UsageBase:       withDefault(e.UsageBase, "https://api.kimi.com/coding/v1"),
			AuthBase:        withDefault(e.AuthBase, "https://auth.kimi.com"),
			GlobalUsageBase: withDefault(e.GlobalUsageBase, "https://api.kimi.ai/coding/v1"),
			GlobalAuthBase:  withDefault(e.GlobalAuthBase, "https://auth.kimi.ai"),
		}, headers: headers}
}

func (p *kimi) bases(region string) (usage, auth string) {
	if region == Global {
		return p.endpoints.GlobalUsageBase, p.endpoints.GlobalAuthBase
	}
	return p.endpoints.UsageBase, p.endpoints.AuthBase
}

func (p *kimi) Fetch(ctx context.Context, client *http.Client, c Credentials, save SaveCredential) (quota.Result, error) {
	region, ok := NormalizeRegion(c.Region)
	if !ok {
		return quota.Result{}, failure(InvalidResponse)
	}
	c.Region = region
	if c.Token != "" {
		c.AccessToken = c.Token
		return p.fetch(ctx, client, c)
	}
	return Refresh(ctx, client, c, save, p.http.now(), 60, p.refresh, p.fetch)
}

func (p *kimi) StartDevice(ctx context.Context, client *http.Client, region string) (DeviceCode, error) {
	region, ok := NormalizeRegion(region)
	if !ok {
		return DeviceCode{}, failure(InvalidResponse)
	}
	_, auth := p.bases(region)
	r, err := p.http.postForm(ctx, client, auth+"/api/oauth/device_authorization", p.headers, values("client_id", kimiClientID))
	if err != nil {
		return DeviceCode{}, err
	}
	if r.code != http.StatusOK {
		return DeviceCode{}, p.http.httpError(r, Unauthorized, true)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return DeviceCode{}, err
	}
	lifetime := o.whole(0, "expires_in")
	if lifetime < 1 || lifetime > 86400 {
		return DeviceCode{}, failure(InvalidResponse)
	}
	suffix := "kimi.com"
	if region == Global {
		suffix = "kimi.ai"
	}
	code, err := formDevice(o, auth, func(host string) bool { return hostSuffix(host, suffix) }, "",
		lifetime, max(1, min(3600, o.whole(5, "interval"))))
	code.Region = region
	return code, err
}

func (p *kimi) PollDevice(ctx context.Context, client *http.Client, code DeviceCode) (PollResult, error) {
	_, auth := p.bases(code.Region)
	r, err := p.http.postForm(ctx, client, auth+"/api/oauth/token", p.headers,
		values("client_id", kimiClientID, "grant_type", deviceGrant, "device_code", code.Code))
	if err != nil {
		return PollResult{}, err
	}
	o, parseErr := decodeObject(r.body)
	if r.code == 200 || r.code == 400 || r.code == 401 {
		if state := oauthPoll(o); state != "" {
			return PollResult{Status: state}, nil
		}
	}
	if r.code != http.StatusOK {
		return PollResult{}, p.http.httpError(r, Unauthorized, true)
	}
	if parseErr != nil {
		return PollResult{}, parseErr
	}
	c, err := p.token(o, code.Region)
	return PollResult{Status: Authorized, Credential: c}, err
}

func (p *kimi) refresh(ctx context.Context, client *http.Client, c Credentials) (Credentials, error) {
	_, auth := p.bases(c.Region)
	r, err := p.http.postForm(ctx, client, auth+"/api/oauth/token", p.headers,
		values("client_id", kimiClientID, "grant_type", "refresh_token", "refresh_token", c.RefreshToken))
	if err != nil {
		return Credentials{}, err
	}
	if r.code != http.StatusOK {
		return Credentials{}, p.http.httpError(r, Unauthorized, true)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return Credentials{}, err
	}
	return p.token(o, c.Region)
}

func (p *kimi) token(o object, region string) (Credentials, error) {
	c := tokenFields(o)
	c.Region = region
	seconds := o.whole(0, "expires_in")
	now := p.http.now().Unix()
	if !validCredential(c.AccessToken) || !validCredential(c.RefreshToken) || seconds <= 0 || seconds > 1<<63-1-now {
		return Credentials{}, failure(InvalidResponse)
	}
	c.ExpiresAt = now + seconds
	return c, nil
}

func (p *kimi) fetch(ctx context.Context, client *http.Client, c Credentials) (quota.Result, error) {
	base, _ := p.bases(c.Region)
	headers := p.headers.Clone()
	headers.Set("Authorization", "Bearer "+c.AccessToken)
	r, err := p.http.get(ctx, client, base+"/usages", headers, true, false)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code != http.StatusOK {
		return quota.Result{}, p.http.httpError(r, Forbidden, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	windows, hasSubscription, err := kimiWindows(o)
	if err != nil {
		return quota.Result{}, err
	}
	key := cacheKey(base, c.AccessToken)
	name, _, found := p.profiles.get(key, p.http.now())
	if !found {
		profile, err := p.http.get(ctx, client, base+"/me", headers, true, false)
		if err == nil && profile.code == 200 {
			body, _ := decodeObject(profile.body)
			name = prefer(kimiPlan(body.text("user_level_name", "userLevelName", "plan_name", "planName")), kimiUserPlan(body))
		}
		duration := 6 * time.Hour
		if name == "" {
			duration = 5 * time.Minute
		}
		p.profiles.put(key, name, p.http.now().Add(duration))
	}
	name = prefer(name, kimiPlan(o.obj("membership", "subscription", "plan").text("title", "name")),
		kimiPlan(o.text("membershipName", "membership_name", "subscriptionName", "subscription_name", "planName", "plan_name")),
		kimiUserPlan(o), kimiPlan(o.obj("usage").text("name", "title")), "套餐信息暂不可用")
	result := p.result("Kimi · "+name, name, windows)
	if !hasSubscription {
		result.Status, result.Message = quota.Error, "仅取得加油包余额，订阅额度与额外用量开关暂不可用"
	}
	return result, nil
}

func kimiWindows(root object) ([]quota.Window, bool, error) {
	legacy := make(map[string]object)
	for _, item := range root.array("limits") {
		o := asObject(item)
		window := o.obj("window")
		unit := strings.ToUpper(window.text("timeUnit", "time_unit"))
		duration := window.whole(0, "duration")
		switch {
		case duration == 5 && (unit == "TIME_UNIT_HOUR" || unit == "HOUR"),
			duration == 300 && (unit == "TIME_UNIT_MINUTE" || unit == "MINUTE"):
			legacy["rolling_5h"] = o.obj("detail")
		case duration == 7 && (unit == "TIME_UNIT_DAY" || unit == "DAY"),
			duration == 1 && (unit == "TIME_UNIT_WEEK" || unit == "WEEK"):
			legacy["weekly"] = o.obj("detail")
		}
	}
	modern := root.obj("usages")
	windows := make([]quota.Window, 0, 6)
	for _, def := range []struct{ id, label, kind, key string }{
		{"rolling_5h", "5 小时", "rolling", "limit_5h"}, {"weekly", "7 天", "rolling", "limit_7d"},
		{"month_total", "月度共享积分", "billing", "limit_month_total"}, {"month_code", "月度编程额度", "billing", "limit_month_code"},
	} {
		source := modern.obj(def.key)
		ratio, err := source.number("used_ratio", "usedRatio")
		if err != nil {
			return nil, false, err
		}
		if ratio == nil {
			source = legacy[def.id]
			ratio, err = kimiLegacyRatio(source)
			if err != nil {
				return nil, false, err
			}
			if ratio == nil && def.id == "weekly" && modern == nil {
				source = root.obj("usage")
				ratio, err = kimiLegacyRatio(source)
				if err != nil {
					return nil, false, err
				}
			}
		}
		if ratio != nil {
			if ratio.Sign() < 0 {
				return nil, false, failure(InvalidResponse)
			}
			reset := source.epoch(false, "reset_time", "resetTime", "resetAt", "reset_at")
			windows = append(windows, quota.PercentWindow(def.id, def.label, def.kind, ratio, reset, ratio.Cmp(big.NewRat(1, 1)) >= 0))
		}
	}
	hasSubscription := len(windows) > 0
	wallets, err := kimiWallet(root.obj("boosterWallet"))
	if err != nil {
		return nil, false, err
	}
	windows = append(windows, wallets...)
	if len(windows) == 0 {
		return nil, false, failure(InvalidResponse)
	}
	return windows, hasSubscription, nil
}

func kimiLegacyRatio(o object) (*big.Rat, error) {
	limit, err := o.number("limit")
	if err != nil || limit == nil {
		return nil, err
	}
	used, err := o.number("used")
	if err != nil {
		return nil, err
	}
	if used == nil {
		remaining, err := o.number("remaining")
		if err != nil || remaining == nil {
			return nil, err
		}
		if remaining.Sign() < 0 {
			return nil, failure(InvalidResponse)
		}
		used = new(big.Rat).Sub(limit, remaining)
		if used.Sign() < 0 {
			used.SetInt64(0)
		}
	}
	if limit.Sign() <= 0 || used.Sign() < 0 {
		return nil, failure(InvalidResponse)
	}
	return used.Quo(used, limit), nil
}

func kimiWallet(wallet object) ([]quota.Window, error) {
	balance := wallet.obj("balance")
	if balance.text("type") != "BOOSTER" {
		return nil, nil
	}
	amount, err := balance.number("amountLeft")
	if err != nil || amount == nil {
		return nil, err
	}
	cap, used := wallet.obj("monthlyChargeLimit"), wallet.obj("monthlyUsed")
	currency := prefer(cap.text("currency"), used.text("currency"), "USD")
	window, err := money("extra_balance", "加油包余额", currency, "prepaid", amount.Quo(amount, big.NewRat(100000000, 1)), nil, nil, false)
	if err != nil {
		return nil, err
	}
	windows := []quota.Window{window}
	if wallet.truth("monthlyChargeLimitEnabled") {
		total, capErr := cap.number("priceInCents")
		spent, usedErr := used.number("priceInCents")
		if capErr != nil || usedErr != nil {
			return nil, failure(InvalidResponse)
		}
		if total != nil && spent != nil {
			total.Quo(total, big.NewRat(100, 1))
			spent.Quo(spent, big.NewRat(100, 1))
			remaining := new(big.Rat).Sub(total, spent)
			if remaining.Sign() < 0 {
				remaining.SetInt64(0)
			}
			w, err := money("extra_spending_cap", "本月额外消费剩余上限", currency, "spending_cap", remaining, total, nil, false)
			if err != nil {
				return nil, err
			}
			windows = append(windows, w)
		}
	}
	return windows, nil
}

func kimiUserPlan(o object) string {
	membership := o.obj("user").obj("membership")
	return prefer(kimiPlan(membership.text("title")), kimiPlan(membership.text("name")), kimiPlan(membership.text("level")))
}

func kimiPlan(raw string) string {
	key := strings.TrimPrefix(strings.ToLower(raw), "level_")
	switch key {
	case "andante", "moderato", "allegro", "allegretto", "go", "plus", "pro", "max", "ultra":
		return strings.ToUpper(key[:1]) + key[1:]
	case "intermediate":
		return "Allegretto"
	case "":
		return ""
	}
	if strings.Contains(key, "limit") || strings.Contains(key, "quota") || strings.Contains(key, "额度") {
		return ""
	}
	return raw
}
