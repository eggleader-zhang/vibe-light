package providers

import (
	"context"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"home-hub-cloud/internal/usage/quota"
)

const codexClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

type codex struct {
	adapter
	auth, usage string
}

func newCodex(o Options) *codex {
	e := o.Endpoints[Codex]
	return &codex{
		adapter: makeAdapter(Descriptor{Codex, "ChatGPT / Codex", OAuthMode, false, quota.Vendor}, o, 128<<10),
		auth:    withDefault(e.AuthBase, "https://auth.openai.com"), usage: withDefault(e.UsageBase, "https://chatgpt.com"),
	}
}

func (p *codex) Fetch(ctx context.Context, client *http.Client, c Credentials, save SaveCredential) (quota.Result, error) {
	return Refresh(ctx, client, c, save, p.http.now(), 300, p.refresh, p.fetch)
}

func (p *codex) StartDevice(ctx context.Context, client *http.Client, _ string) (DeviceCode, error) {
	r, err := p.http.postJSON(ctx, client, p.auth+"/api/accounts/deviceauth/usercode", map[string]string{"client_id": codexClientID})
	if err != nil {
		return DeviceCode{}, err
	}
	if r.code != http.StatusOK {
		return DeviceCode{}, p.http.httpError(r, Unauthorized, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return DeviceCode{}, err
	}
	d := DeviceCode{Code: o.text("device_auth_id"), UserCode: o.text("user_code", "usercode"),
		VerificationURL: p.auth + "/codex/device", Interval: max(1, o.whole(5, "interval")), ExpiresIn: 900}
	if !validCredential(d.Code) || !validCredential(d.UserCode) {
		return DeviceCode{}, failure(InvalidResponse)
	}
	return d, nil
}

func (p *codex) PollDevice(ctx context.Context, client *http.Client, d DeviceCode) (PollResult, error) {
	r, err := p.http.postJSON(ctx, client, p.auth+"/api/accounts/deviceauth/token", map[string]string{"device_auth_id": d.Code, "user_code": d.UserCode})
	if err != nil {
		return PollResult{}, err
	}
	o, parseErr := decodeObject(r.body)
	if state := oauthPoll(o); state != "" {
		return PollResult{Status: state}, nil
	}
	if r.code == http.StatusForbidden || r.code == http.StatusNotFound {
		return PollResult{Status: Pending}, nil
	}
	if r.code != http.StatusOK {
		return PollResult{}, p.http.httpError(r, Unauthorized, false)
	}
	code, verifier := o.text("authorization_code"), o.text("code_verifier")
	if parseErr != nil || code == "" || verifier == "" {
		return PollResult{}, failure(InvalidResponse)
	}
	r, err = p.http.postForm(ctx, client, p.auth+"/oauth/token", nil, values(
		"grant_type", "authorization_code", "code", code, "code_verifier", verifier,
		"redirect_uri", p.auth+"/deviceauth/callback", "client_id", codexClientID))
	if err != nil {
		return PollResult{}, err
	}
	c, err := p.readToken(r, Credentials{}, true)
	return PollResult{Status: Authorized, Credential: c}, err
}

func (p *codex) refresh(ctx context.Context, client *http.Client, previous Credentials) (Credentials, error) {
	r, err := p.http.postJSON(ctx, client, p.auth+"/oauth/token", map[string]string{
		"client_id": codexClientID, "grant_type": "refresh_token", "refresh_token": previous.RefreshToken,
	})
	if err != nil {
		return Credentials{}, err
	}
	return p.readToken(r, previous, false)
}

func (p *codex) readToken(r response, previous Credentials, initial bool) (Credentials, error) {
	if r.code != http.StatusOK {
		return Credentials{}, p.http.httpError(r, Unauthorized, !initial)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return Credentials{}, err
	}
	fresh := tokenFields(o)
	if fresh.AccessToken == "" && fresh.RefreshToken == "" && fresh.IDToken == "" {
		return Credentials{}, failure(InvalidResponse)
	}
	merged := mergeTokens(previous, fresh)
	identity := jwt(merged.IDToken)
	if identity == nil || !validCredential(merged.AccessToken) || !validCredential(merged.RefreshToken) {
		return Credentials{}, failure(InvalidResponse)
	}
	claims := identity.obj("https://api.openai.com/auth")
	merged.AccountID = prefer(claims.text("chatgpt_account_id"), previous.AccountID)
	merged.PlanType = prefer(claims.text("chatgpt_plan_type"), previous.PlanType)
	if !validCredential(merged.AccountID) {
		return Credentials{}, failure(InvalidResponse)
	}
	if access := jwt(merged.AccessToken); access != nil {
		merged.ExpiresAt = access.whole(0, "exp")
	}
	return merged, nil
}

func (p *codex) fetch(ctx context.Context, client *http.Client, c Credentials) (quota.Result, error) {
	if !validCredential(c.AccountID) {
		return quota.Result{}, failure(CredentialMissing)
	}
	headers := bearer(c.AccessToken)
	headers.Set("ChatGPT-Account-Id", c.AccountID)
	r, err := p.http.get(ctx, client, p.usage+"/backend-api/wham/usage", headers, false, true)
	if err != nil {
		return quota.Result{}, err
	}
	if r.code != http.StatusOK {
		return quota.Result{}, p.http.httpError(r, Entitlement, false)
	}
	o, err := decodeObject(r.body)
	if err != nil {
		return quota.Result{}, err
	}
	windows, err := codexWindows(o)
	if err != nil {
		return quota.Result{}, err
	}
	plan := prefer(o.text("plan_type"), o.obj("rateLimits").text("planType"), c.PlanType)
	result := p.result(codexPlan(plan), plan, windows)
	var overage *bool
	if o.obj("credits").truth("has_credits") {
		overage = quota.Ptr(true)
	}
	result.Status, result.Message = quota.Availability(windows, overage)
	return result, nil
}

func codexWindows(root object) ([]quota.Window, error) {
	type pool struct {
		id, label string
		rate      object
	}
	pools := []pool{{"codex", "", root.obj("rate_limit", "rateLimits")}}
	seen := make(map[string]bool)
	for _, entry := range root.array("additional_rate_limits") {
		o := asObject(entry)
		id := o.text("metered_feature")
		if id != "" && !seen[id] && o.obj("rate_limit") != nil {
			pools = append(pools, pool{id, prefer(o.text("limit_name"), id), o.obj("rate_limit")})
			seen[id] = true
		}
	}
	if review := root.obj("code_review_rate_limit"); review != nil && !seen["code_review"] {
		pools = append(pools, pool{"code_review", "代码审查", review})
	}
	windows := make([]quota.Window, 0)
	for i, p := range pools {
		for _, slot := range []string{"primary", "secondary"} {
			o := p.rate.obj(slot+"_window", slot)
			if o == nil {
				continue
			}
			used, err := o.number("used_percent", "usedPercent")
			if err != nil || used == nil || used.Sign() < 0 {
				return nil, failure(InvalidResponse)
			}
			seconds := o.integer("limit_window_seconds")
			if mins := o.integer("windowDurationMins"); seconds == nil && mins != nil && *mins >= 0 && *mins <= (1<<63-1)/60 {
				seconds = quota.Ptr(*mins * 60)
			}
			id, label := codexWindowName(slot, seconds)
			if i != 0 {
				identity := "null"
				if seconds != nil {
					identity = strconv.FormatInt(*seconds, 10)
				} else {
					label = slot
				}
				id, label = quota.StableID("codex_"+slot, p.id+":"+identity), p.label+" / "+label
			}
			limited := used.Cmp(big.NewRat(100, 1)) >= 0 || p.rate.truth("rate_limit_reached") ||
				(p.rate.bool("allowed") != nil && !p.rate.truth("allowed"))
			w := quota.PercentWindow(id, label, "rolling", used.Quo(used, big.NewRat(100, 1)),
				o.epoch(false, "reset_at", "resetsAt"), limited)
			w.PoolID, w.Blocking = p.id, p.id != "code_review"
			windows = append(windows, w)
		}
	}
	credit := root.obj("credits")
	balance, err := credit.number("balance")
	if err != nil || (balance != nil && balance.Sign() < 0) {
		return nil, failure(InvalidResponse)
	}
	if balance != nil || credit.truth("unlimited") {
		w := quota.Window{ID: "credits", Label: "额外积分", Kind: "prepaid", Unit: "credits", Status: quota.OK, Unlimited: credit.truth("unlimited")}
		if balance != nil {
			num, ok := quota.ScaledInt(balance, 1, false)
			if !ok {
				return nil, failure(InvalidResponse)
			}
			w.Remaining, w.DisplayAmount = &num, quota.DecimalText(balance)
		}
		if w.Unlimited {
			w.DisplayAmount = "不限额"
		} else if (credit.bool("has_credits") != nil && !credit.truth("has_credits")) || balance.Sign() == 0 {
			w.Status = quota.RateLimited
		}
		windows = append(windows, w)
	}
	if count := root.obj("rate_limit_reset_credits").integer("available_count"); count != nil {
		if *count < 0 {
			return nil, failure(InvalidResponse)
		}
		windows = append(windows, quota.Window{ID: "available_resets", Label: "可用限额重置次数",
			Kind: "informational", Unit: "resets", Status: quota.OK, Remaining: count})
	}
	if len(windows) == 0 {
		return nil, failure(InvalidResponse)
	}
	return windows, nil
}

func codexWindowName(slot string, duration *int64) (string, string) {
	id := slot + "_window"
	if duration == nil {
		if slot == "primary" {
			return id, "主限额"
		}
		return id, "次限额"
	}
	d := *duration
	switch {
	case d == 18000:
		return "rolling_5h", "5 小时限额"
	case d == 604800:
		return "weekly", "周限额"
	case d%86400 == 0:
		if d/86400 >= 28 && d/86400 <= 31 {
			id = "monthly"
		}
		return id, fmt.Sprintf("%d 天限额", d/86400)
	case d%3600 == 0:
		return id, fmt.Sprintf("%d 小时限额", d/3600)
	default:
		return id, "滚动限额"
	}
}

func codexPlan(raw string) string {
	plans := map[string]string{
		"free": "Free", "go": "Go", "plus": "Plus", "prolite": "Pro Lite", "pro_lite": "Pro Lite",
		"pro": "Pro", "promax": "Pro Max", "pro_max": "Pro Max", "pro5x": "Pro5X", "pro_5x": "Pro5X", "pro-5x": "Pro5X",
		"pro20x": "Pro20X", "pro_20x": "Pro20X", "pro-20x": "Pro20X", "team": "Business", "business": "Business",
		"enterprise": "Enterprise", "edu": "Edu", "education": "Edu", "edu_plus": "Edu Plus",
	}
	return strings.TrimSpace("ChatGPT " + prefer(plans[strings.ToLower(raw)], raw))
}
