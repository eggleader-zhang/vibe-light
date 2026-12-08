package providers

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"home-hub-cloud/internal/usage/quota"
)

type deepSeek struct {
	adapter
	base string
}

func newDeepSeek(o Options) *deepSeek {
	return &deepSeek{adapter: makeAdapter(Descriptor{DeepSeek, "DeepSeek API", TokenMode, true, quota.OfficialAPI}, o, 64<<10),
		base: withDefault(o.Endpoints[DeepSeek].UsageBase, "https://api.deepseek.com")}
}

func (p *deepSeek) Fetch(ctx context.Context, client *http.Client, c Credentials, _ SaveCredential) (quota.Result, error) {
	if !validCredential(c.Token) {
		return quota.Result{}, failure(CredentialMissing)
	}
	r, err := p.http.get(ctx, client, p.base+"/user/balance", bearer(c.Token), false, true)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code != 200 {
		return quota.Result{}, p.http.httpError(r, Forbidden, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	windows, anyFunded, err := deepSeekBalances(o)
	if err != nil {
		return quota.Result{}, err
	}
	available := o.bool("is_available")
	if o["is_available"] != nil && available == nil {
		return quota.Result{}, failure(InvalidResponse)
	}
	result := p.result("DeepSeek API", "", windows)
	switch {
	case available != nil && !*available:
		result.Status, result.Message = quota.RateLimited, "服务端标记当前余额不可用于 API 调用"
	case !anyFunded:
		result.Status, result.Message = quota.RateLimited, "可用余额已用完"
	case available == nil:
		result.Status, result.Message = quota.Error, "已取得余额，但服务端未提供可用状态"
	default:
		result.Status, result.Message = quota.OK, "API 总余额"
	}
	return result, nil
}

var currencyID = regexp.MustCompile(`[^a-z0-9]+`)

func deepSeekBalances(o object) ([]quota.Window, bool, error) {
	windows := make([]quota.Window, 0)
	anyFunded := false
	for _, item := range o.array("balance_infos") {
		balance := asObject(item)
		currency := strings.ToUpper(balance.text("currency"))
		if currency == "" {
			continue
		}
		exact, err := balance.number("total_balance")
		if err != nil || exact == nil {
			return nil, false, failure(InvalidResponse)
		}
		cents, ok := quota.ScaledInt(exact, 100, true)
		if !ok {
			return nil, false, failure(InvalidResponse)
		}
		for _, key := range []string{"granted_balance", "topped_up_balance"} {
			amount, err := balance.number(key)
			if err != nil || (amount != nil && amount.Sign() < 0) {
				return nil, false, failure(InvalidResponse)
			}
		}
		id := strings.Trim(currencyID.ReplaceAllString(strings.ToLower(currency), "-"), "-")
		if len(id) > 40 {
			id = strings.TrimRight(id[:40], "-")
		}
		empty := exact.Sign() == 0
		status := quota.OK
		if empty {
			status = quota.RateLimited
		}
		windows = append(windows, quota.Window{
			ID: prefer(id, "balance"), Label: currency + " 总余额", Kind: "prepaid", Unit: "cents", Status: status,
			Remaining: &cents, Exceeded: &empty, DisplayAmount: quota.DecimalText(exact) + " " + currency,
		})
		anyFunded = anyFunded || !empty
	}
	if len(windows) == 0 {
		return nil, false, failure(InvalidResponse)
	}
	return windows, anyFunded, nil
}

type ollama struct {
	adapter
	base     string
	profiles recent[string]
	balances recent[quota.Result]
}

func newOllama(o Options) *ollama {
	return &ollama{adapter: makeAdapter(Descriptor{Ollama, "Ollama Cloud", TokenMode, true, quota.OfficialAPI}, o, 256<<10),
		base: withDefault(o.Endpoints[Ollama].UsageBase, "https://ollama.com")}
}

func (p *ollama) Fetch(ctx context.Context, client *http.Client, c Credentials, _ SaveCredential) (quota.Result, error) {
	if !validCredential(c.Token) {
		return quota.Result{}, failure(CredentialMissing)
	}
	now := p.http.now()
	key := cacheKey(c.Token)
	if result, _, ok := p.balances.get(key, now); ok {
		result.Windows = append([]quota.Window(nil), result.Windows...)
		return result, nil
	}
	headers := bearer(c.Token)
	headers.Set("User-Agent", "AI-Usage-Companion-Android/2026.11")
	r, err := p.http.get(ctx, client, p.base+"/api/balance", headers, true, false)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code != 200 {
		return quota.Result{}, p.http.httpError(r, Forbidden, false)
	}
	root, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	windows, err := ollamaWindows(root)
	if err != nil {
		return quota.Result{}, err
	}
	plan, _, found := p.profiles.get(key, now)
	if !found {
		r, err := p.http.read(ctx, client, http.MethodPost, p.base+"/api/me", headers, "", nil, true, false)
		if err == nil && r.code == 200 {
			o, _ := decodeObject(r.body)
			plan = ollamaPlanField(o)
		}
		duration := 6 * time.Hour
		if plan == "" {
			duration = 5 * time.Minute
		}
		p.profiles.put(key, plan, now.Add(duration))
	}
	plan = prefer(plan, ollamaPlanField(root), "pro")
	result := p.result("Ollama / "+ollamaPlan(plan), plan, windows)
	result.Status, result.Message = quota.Availability(windows, quota.Ptr(true))
	result.MeasuredAt = now.Unix()
	cached := result
	cached.Windows = append([]quota.Window(nil), windows...)
	p.balances.put(key, cached, now.Add(time.Minute))
	return result, nil
}

func ollamaWindows(root object) ([]quota.Window, error) {
	included := root.obj("included")
	if included == nil {
		return nil, failure(InvalidResponse)
	}
	balance, err := included.number("balance_usd")
	_, hasSession := included["session"]
	_, hasWeekly := included["weekly"]
	if err != nil || (balance != nil && (hasSession || hasWeekly)) {
		return nil, failure(InvalidResponse)
	}
	windows := make([]quota.Window, 0, 3)
	if balance != nil {
		allowance, err := included.number("allowance_usd")
		if err != nil || balance.Sign() < 0 || (allowance != nil && allowance.Sign() < 0) {
			return nil, failure(InvalidResponse)
		}
		period := included.obj("period")
		start, end := period.epoch(false, "from"), period.epoch(false, "until")
		if start != nil && end != nil && *end <= *start {
			return nil, failure(InvalidResponse)
		}
		if allowance == nil || allowance.Sign() != 0 || balance.Sign() > 0 {
			w, err := money("monthly", "套餐内月度余额", "USD", "billing", balance, allowance, end, true)
			if err != nil {
				return nil, err
			}
			windows = append(windows, w)
		}
	}
	for _, item := range []struct{ key, label string }{{"session", "会话额度"}, {"weekly", "周额度"}} {
		_, found := included[item.key]
		if !found {
			continue
		}
		bucket := included.obj(item.key)
		percent, err := grokRatio(bucket, "remaining_percent")
		if err != nil || percent == nil {
			return nil, failure(InvalidResponse)
		}
		remaining := quota.BasisPoints(percent)
		status := quota.OK
		if percent.Sign() == 0 {
			status = quota.RateLimited
		}
		windows = append(windows, quota.Window{ID: item.key, Label: item.label, Kind: "rolling",
			Used: quota.Ptr(10000 - remaining), Limit: quota.Ptr(int64(10000)), Remaining: &remaining, Unit: "basis_points",
			Percent: &remaining, ResetAt: bucket.epoch(false, "resets_at"), Status: status, Blocking: true})
	}
	purchased, err := root.obj("purchased").number("balance_usd")
	if err != nil {
		return nil, err
	}
	if purchased != nil {
		w, err := money("purchased_balance", "充值余额", "USD", "prepaid", purchased, nil, nil, false)
		if err != nil {
			return nil, err
		}
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return nil, failure(InvalidResponse)
	}
	return windows, nil
}

func ollamaPlanField(o object) string {
	keys := []string{"plan", "Plan", "plan_type", "planType"}
	return prefer(o.text(keys...), o.obj("subscription").text(keys...), o.obj("user").text(keys...),
		o.obj("account").text(keys...), o.obj("profile").text(keys...))
}

func ollamaPlan(raw string) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, raw)
	switch strings.TrimPrefix(key, "ollama") {
	case "", "cloud", "pro":
		return "Pro"
	case "max":
		return "Max"
	case "team":
		return "Team"
	case "free":
		return "Free"
	case "payasyougo", "payg":
		return "Pay as you go"
	default:
		return prefer(strings.TrimSpace(strings.TrimPrefix(raw, "Ollama")), raw)
	}
}
