package providers

import (
	"context"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode"

	"home-hub-cloud/internal/usage/quota"
)

const (
	grokClientID = "b1a00492-073a-47ea-816f-4c329264a828"
	grokScope    = "openid profile email offline_access grok-cli:access api:access conversations:read conversations:write"
)

type grok struct {
	adapter
	auth, usage string
	profiles    recent[string]
}

func newGrok(o Options) *grok {
	e := o.Endpoints[Grok]
	return &grok{adapter: makeAdapter(Descriptor{Grok, "Grok / SuperGrok", OAuthMode, false, quota.Vendor}, o, 128<<10),
		auth: withDefault(e.AuthBase, "https://auth.x.ai"), usage: withDefault(e.UsageBase, "https://cli-chat-proxy.grok.com")}
}

func (p *grok) Fetch(ctx context.Context, client *http.Client, c Credentials, save SaveCredential) (quota.Result, error) {
	return Refresh(ctx, client, c, save, p.http.now(), 300, p.refresh, p.fetch)
}

func (p *grok) StartDevice(ctx context.Context, client *http.Client, _ string) (DeviceCode, error) {
	r, err := p.http.postForm(ctx, client, p.auth+"/oauth2/device/code", nil, values("client_id", grokClientID, "scope", grokScope))
	if err != nil {
		return DeviceCode{}, err
	}
	if r.code != 200 {
		return DeviceCode{}, p.http.httpError(r, Unauthorized, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return DeviceCode{}, err
	}
	return formDevice(o, p.auth, func(host string) bool { return hostSuffix(host, "x.ai") || hostSuffix(host, "grok.com") }, "",
		max(30, min(86400, o.whole(900, "expires_in"))), max(1, min(3600, o.whole(5, "interval"))))
}

func (p *grok) PollDevice(ctx context.Context, client *http.Client, code DeviceCode) (PollResult, error) {
	r, err := p.http.postForm(ctx, client, p.auth+"/oauth2/token", nil, values("client_id", grokClientID, "grant_type", deviceGrant, "device_code", code.Code))
	if err != nil {
		return PollResult{}, err
	}
	if r.code == 400 || r.code == 401 {
		o, _ := decodeObject(r.body)
		if status := oauthPoll(o); status != "" {
			return PollResult{Status: status}, nil
		}
	}
	c, err := p.token(r, Credentials{}, true)
	return PollResult{Status: Authorized, Credential: c}, err
}

func (p *grok) refresh(ctx context.Context, client *http.Client, c Credentials) (Credentials, error) {
	r, err := p.http.postForm(ctx, client, p.auth+"/oauth2/token", nil, values("client_id", grokClientID, "grant_type", "refresh_token", "refresh_token", c.RefreshToken))
	if err != nil {
		return Credentials{}, err
	}
	return p.token(r, c, false)
}

func (p *grok) token(r response, old Credentials, initial bool) (Credentials, error) {
	if r.code != 200 {
		return Credentials{}, p.http.httpError(r, Unauthorized, true)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return Credentials{}, err
	}
	fresh := tokenFields(o)
	if fresh.AccessToken == "" && fresh.RefreshToken == "" && fresh.IDToken == "" {
		return Credentials{}, failure(InvalidResponse)
	}
	c := mergeTokens(old, fresh)
	if !validCredential(c.AccessToken) || !validCredential(c.RefreshToken) {
		return Credentials{}, failure(InvalidResponse)
	}
	identity := jwt(prefer(fresh.IDToken, c.AccessToken))
	if initial && identity == nil {
		return Credentials{}, failure(InvalidResponse)
	}
	c.AccountID = prefer(identity.text("sub", "user_id", "userId"), old.AccountID, identity.text("email"), "personal")
	c.PlanType = prefer(identity.text("tier", "plan", "subscription_tier"), old.PlanType)
	if exp := jwt(c.AccessToken).integer("exp"); exp != nil {
		c.ExpiresAt = *exp
	} else if seconds, now := o.whole(0, "expires_in"), p.http.now().Unix(); seconds > 0 && seconds <= 1<<63-1-now {
		c.ExpiresAt = now + seconds
	}
	return c, nil
}

func (p *grok) fetch(ctx context.Context, client *http.Client, c Credentials) (quota.Result, error) {
	headers := bearer(c.AccessToken)
	headers.Set("X-XAI-Token-Auth", "xai-grok-cli")
	key := cacheKey(c.AccessToken)
	plan, _, found := p.profiles.get(key, p.http.now())
	if !found {
		plan = p.profile(ctx, client, headers)
		duration := 6 * time.Hour
		if plan == "" {
			duration = 5 * time.Minute
		}
		p.profiles.put(key, plan, p.http.now().Add(duration))
	}
	r, err := p.http.get(ctx, client, p.usage+"/v1/billing?format=credits", headers, false, true)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code >= 500 && r.code < 600 {
		r, err = p.http.read(ctx, client, http.MethodPost, p.usage+"/v1/rpc.Billing/GetUserBillingCredits", headers, "application/json", []byte("{}"), false, true)
		if err != nil {
			return quota.Result{}, err
		}
	}
	if r.code == http.StatusPaymentRequired {
		return quota.Result{}, &Failure{Kind: Entitlement, HTTPStatus: r.code}
	}
	if r.code == http.StatusUpgradeRequired {
		return quota.Result{}, &Failure{Kind: Upgrade, HTTPStatus: r.code}
	}
	if r.code != 200 {
		return quota.Result{}, p.http.httpError(r, Entitlement, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	limits, err := grokLimits(o)
	if err != nil {
		return quota.Result{}, err
	}
	balances, err := grokBalances(o)
	if err != nil {
		return quota.Result{}, err
	}
	if len(limits) == 0 && len(balances) == 0 {
		return quota.Result{}, failure(InvalidResponse)
	}
	plan = prefer(plan, c.PlanType)
	result := p.result(grokPlan(plan), plan, append(limits, balances...))
	if len(limits) == 0 {
		result.Status, result.Message = quota.Error, "仅取得余额，订阅额度与额外用量开关暂不可用"
	}
	return result, nil
}

func (p *grok) profile(ctx context.Context, client *http.Client, headers http.Header) string {
	r, err := p.http.get(ctx, client, p.usage+"/v1/user?include=subscription", headers, false, false)
	if err != nil || r.code != 200 {
		return ""
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return ""
	}
	user := o.obj("user")
	if user == nil {
		user = o
	}
	sub := o.obj("subscription")
	if sub == nil {
		sub = user.obj("subscription")
	}
	userPlan := prefer(o.text("subscription_tier_display", "subscriptionTierDisplay", "subscriptionTier", "subscription_tier"),
		sub.text("tier_display", "displayName", "display_name", "name", "tier", "plan"),
		user.text("subscriptionTier", "subscription_tier", "tier"), o.text("tier"))
	r, err = p.http.get(ctx, client, p.usage+"/v1/settings", headers, false, false)
	if err == nil && r.code == 200 {
		settings, _ := decodeObject(r.body)
		for _, value := range []object{settings, settings.obj("settings"), settings.obj("subscription")} {
			if plan := value.text("subscription_tier_display", "subscriptionTierDisplay", "subscription_tier", "subscriptionTier"); plan != "" {
				return plan
			}
		}
	}
	return userPlan
}

func grokPlan(raw string) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, raw)
	switch key {
	case "", "grok":
		return "Grok / SuperGrok"
	case "supergrok":
		return "SuperGrok"
	case "supergrokheavy", "heavy", "grokheavy":
		return "SuperGrok Heavy"
	case "grokbuild", "build":
		return "Grok Build"
	default:
		return raw
	}
}

func grokConfig(root object) object {
	if config := root.obj("config"); config != nil {
		return config
	}
	return root
}

func grokLimits(root object) ([]quota.Window, error) {
	config := grokConfig(root)
	unified := config.truth("isUnifiedBillingUser") || config.truth("is_unified_billing_user") ||
		root.truth("isUnifiedBillingUser") || root.truth("is_unified_billing_user")
	if unified {
		w, err := grokCurrent(config, root, true)
		if w != nil || err != nil {
			return oneWindow(w), err
		}
	}
	credits := root.array("consumableCredits", "consumable_credits")
	if credits == nil {
		credits = config.array("consumableCredits", "consumable_credits")
	}
	windows := make([]quota.Window, 0, len(credits))
	seen := make(map[[2]string]bool)
	for _, item := range credits {
		o := asObject(item)
		if o == nil {
			continue
		}
		w, err := grokConsumable(o)
		if err != nil {
			return nil, err
		}
		if w != nil {
			key := [2]string{w.ID, w.PoolID}
			if !seen[key] {
				windows = append(windows, *w)
				seen[key] = true
			}
		}
	}
	if len(windows) != 0 {
		return windows, nil
	}
	w, err := grokCurrent(config, root, unified)
	return oneWindow(w), err
}

func oneWindow(w *quota.Window) []quota.Window {
	if w == nil {
		return nil
	}
	return []quota.Window{*w}
}

type grokWindow struct{ id, label, kind string }

func grokConsumable(o object) (*quota.Window, error) {
	var hints []string
	for _, key := range []string{"assetType", "asset_type", "window", "windowType", "window_type", "type", "id", "name"} {
		hints = append(hints, o.text(key))
	}
	duration := o.whole(0, "durationSeconds", "duration_seconds", "windowSeconds", "window_seconds")
	if duration == 0 {
		duration = periodDuration(o.epoch(true, "start", "periodStart", "period_start"), o.epoch(true, "end", "periodEnd", "period_end", "resetsAt", "resetAt"))
	}
	class := classifyGrok(strings.Join(hints, " "), duration)
	if class.id == "" {
		return nil, nil
	}
	ratio, err := grokRatio(o, "usedPercent", "used_percent", "usagePercent", "usage_percent", "percent")
	if err == nil && ratio == nil {
		ratio, err = grokDerivedRatio(o)
	}
	if ratio == nil || err != nil {
		return nil, err
	}
	pool := o.text("poolId", "modelGroup", "modelId")
	if pool != "" {
		class.id = quota.StableID("grok", pool+":"+class.id)
	}
	w := quota.PercentWindow(class.id, class.label, class.kind, ratio,
		o.epoch(true, "resetsAt", "resetAt", "reset_at", "resetTime", "reset_time", "expiresAt", "end"), ratio.Cmp(big.NewRat(1, 1)) >= 0)
	w.PoolID = pool
	return &w, nil
}

func grokCurrent(config, root object, unified bool) (*quota.Window, error) {
	period := config.obj("currentPeriod", "current_period")
	start, end := period.epoch(true, "start"), period.epoch(true, "end")
	if start == nil {
		start = config.epoch(true, "billingPeriodStart", "billing_period_start")
	}
	if end == nil {
		end = config.epoch(true, "billingPeriodEnd", "billing_period_end")
	}
	if end == nil {
		end = root.epoch(true, "billingPeriodEnd", "billing_period_end")
	}
	duration := periodDuration(start, end)
	class := classifyGrok(period.text("type", "periodType", "period_type"), duration)
	ratio, err := grokRatio(config, "creditUsagePercent", "credit_usage_percent")
	if !unified && ratio == nil && err == nil {
		ratio, err = grokDerivedRatio(config)
	}
	if ratio == nil && err == nil {
		ratio, err = grokRatio(root, "creditUsagePercent", "credit_usage_percent")
	}
	if ratio == nil && err == nil && unified && period != nil && class.id != "" && duration > 0 {
		ratio = new(big.Rat)
	}
	if ratio == nil || err != nil {
		return nil, err
	}
	if class.id == "" {
		class = grokWindow{"subscription", "订阅额度", "unknown"}
	}
	w := quota.PercentWindow(class.id, class.label, class.kind, ratio, end, ratio.Cmp(big.NewRat(1, 1)) >= 0)
	return &w, nil
}

func classifyGrok(hint string, seconds int64) grokWindow {
	hint = strings.ToLower(hint)
	for _, entry := range []struct {
		window   grokWindow
		min, max int64
		hints    []string
	}{
		{grokWindow{"rolling_2h", "2 小时", "rolling"}, 6000, 9000, []string{"2h", "2-hour", "two_hour", "two-hour", "rate_limit_2h"}},
		{grokWindow{"daily", "24 小时", "rolling"}, 80000, 90000, []string{"24h", "24-hour", "daily", "day", "rate_limit_24h"}},
		{grokWindow{"rolling_5h", "5 小时", "rolling"}, 16000, 20000, []string{"5h", "5-hour", "five_hour", "rolling_5h"}},
		{grokWindow{"weekly", "7 天", "calendar"}, 500000, 700000, []string{"week", "weekly", "7d", "7-day"}},
		{grokWindow{"monthly", "月限额", "calendar"}, 2000000, 3000000, []string{"month", "monthly"}},
	} {
		if seconds >= entry.min && seconds <= entry.max {
			return entry.window
		}
		for _, token := range entry.hints {
			if strings.Contains(hint, token) {
				return entry.window
			}
		}
	}
	return grokWindow{}
}

func periodDuration(start, end *int64) int64 {
	if start != nil && end != nil && *start >= 0 && *end > *start {
		return *end - *start
	}
	return 0
}

func grokRatio(o object, keys ...string) (*big.Rat, error) {
	ratio, err := o.number(keys...)
	if ratio == nil || err != nil {
		return nil, err
	}
	if ratio.Sign() < 0 || ratio.Cmp(big.NewRat(100, 1)) > 0 {
		return nil, failure(InvalidResponse)
	}
	return ratio.Quo(ratio, big.NewRat(100, 1)), nil
}

func grokAmount(o object, keys ...string) (*big.Rat, error) {
	if nested := asObject(o.first(keys...)); nested != nil {
		return nested.number("val", "value", "amount")
	}
	return o.number(keys...)
}

func grokDerivedRatio(o object) (*big.Rat, error) {
	limit, err := grokAmount(o, "limit", "cap", "monthlyLimit", "monthly_limit")
	if err != nil || limit == nil || limit.Sign() <= 0 {
		return nil, err
	}
	remaining, err := grokAmount(o, "remaining", "remain")
	if err != nil {
		return nil, err
	}
	var used *big.Rat
	if remaining != nil {
		used = new(big.Rat).Sub(limit, remaining)
	} else {
		used, err = grokAmount(o, "used", "includedUsed", "included_used", "totalUsed", "total_used")
	}
	if used == nil || err != nil {
		return nil, err
	}
	if used.Sign() < 0 {
		used.SetInt64(0)
	}
	return minRatio(used.Quo(used, limit)), nil
}

func grokBalances(root object) ([]quota.Window, error) {
	config := grokConfig(root)
	windows := make([]quota.Window, 0, 2)
	balance := config.obj("prepaidBalance", "prepaid_balance")
	if balance == nil {
		balance = root.obj("prepaidBalance", "prepaid_balance")
	}
	explicitUSD, err := config.number("prepaidBalanceUsd", "prepaid_balance_usd")
	if err != nil {
		return nil, err
	}
	amount, err := balance.number("val", "amount", "balance")
	if err != nil {
		return nil, err
	}
	currency := balance.text("currency")
	unified := config.truth("isUnifiedBillingUser") || config.truth("is_unified_billing_user") ||
		root.truth("isUnifiedBillingUser") || root.truth("is_unified_billing_user")
	if balance != nil && amount == nil && unified {
		amount = new(big.Rat)
	}
	if explicitUSD != nil {
		amount, currency = explicitUSD, "USD"
	}
	if amount != nil {
		if currency != "" {
			w, err := money("prepaid_balance", "额外使用余额", currency, "prepaid", amount, nil, nil, false)
			if err != nil {
				return nil, err
			}
			windows = append(windows, w)
		} else if unified {
			w, err := money("prepaid_balance", "额外使用余额", "USD", "prepaid", new(big.Rat).Quo(amount, big.NewRat(100, 1)), nil, nil, false)
			if err != nil {
				return nil, err
			}
			windows = append(windows, w)
		} else {
			integer, ok := quota.ScaledInt(amount, 1, false)
			if !ok {
				return nil, failure(InvalidResponse)
			}
			status := quota.OK
			if amount.Sign() == 0 {
				status = quota.RateLimited
			}
			windows = append(windows, quota.Window{ID: "prepaid_balance", Label: "额外余额（平台原始单位）",
				Kind: "prepaid", Unit: "platform_units", Status: status, Remaining: &integer, DisplayAmount: quota.DecimalText(amount)})
		}
	}

	cap, capErr := grokCents(config, "onDemandCap", "on_demand_cap")
	used, usedErr := grokCents(config, "onDemandUsed", "on_demand_used")
	if capErr != nil || usedErr != nil {
		return nil, failure(InvalidResponse)
	}
	if cap != nil || used != nil {
		w := quota.Window{ID: "additional_usage_cap", Label: "额外消费上限", Kind: "spending_cap", Unit: "cents", Status: quota.OK, Used: used, Limit: cap}
		if cap != nil && used != nil {
			remaining := max(0, *cap-*used)
			w.Remaining = &remaining
			w.DisplayAmount = quota.DecimalText(big.NewRat(remaining, 100)) + " USD"
			if *cap > 0 {
				w.Percent = quota.Ptr(quota.BasisPoints(big.NewRat(remaining, *cap)))
			}
			w.Exceeded = quota.Ptr(*used >= *cap)
			if *w.Exceeded {
				w.Status = quota.RateLimited
			}
		} else if cap != nil {
			w.DisplayAmount = quota.DecimalText(big.NewRat(*cap, 100)) + " USD"
		} else {
			w.DisplayAmount = quota.DecimalText(big.NewRat(*used, 100)) + " USD"
		}
		windows = append(windows, w)
	}
	return windows, nil
}

func grokCents(o object, keys ...string) (*int64, error) {
	value := o.first(keys...)
	if value == nil {
		return nil, nil
	}
	if nested := asObject(value); nested != nil {
		value = nested.first("val")
		if value == nil {
			return quota.Ptr(int64(0)), nil
		}
	}
	input := object{"cents": value}
	num := input.integer("cents")
	if num == nil || *num < 0 {
		return nil, failure(InvalidResponse)
	}
	return num, nil
}
