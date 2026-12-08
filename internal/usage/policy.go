package usage

import (
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"
)

func normalizeSubscription(sub Subscription) Subscription {
	windows := make([]quota.Window, 0, len(sub.Limits))
	for _, w := range sub.Limits {
		if keepWindow(sub.ProviderID, w) {
			windows = append(windows, w)
		}
	}
	refreshStatus := sub.Status == quota.OK || sub.Status == quota.RateLimited
	switch sub.ProviderID {
	case providers.Ollama:
		if refreshStatus {
			sub.Status, _ = quota.Availability(windows, nil)
		}
	case providers.DeepSeek:
		if refreshStatus && len(windows) == 0 {
			sub.Status = quota.Error
		}
	case providers.Codex, providers.Grok:
		if refreshStatus && len(windows) != len(sub.Limits) {
			sub.Status, _ = quota.Availability(windows, nil)
		}
	}
	if payAsYouGo(sub.ProviderID, windows) {
		sort.SliceStable(windows, func(i, j int) bool {
			return windows[i].Kind == "prepaid" && windows[j].Kind != "prepaid"
		})
	} else {
		sort.SliceStable(windows, func(i, j int) bool {
			return windowOrder(windows[i]) < windowOrder(windows[j])
		})
	}
	sub.Limits = windows
	return sub
}

func keepWindow(provider string, w quota.Window) bool {
	switch {
	case provider == providers.Ollama:
		return w.ID == "monthly"
	case provider == providers.DeepSeek:
		return w.Kind == "prepaid"
	case w.ID == "credits" || w.ID == "available_resets":
		return provider == providers.Codex
	case provider != providers.Codex && provider != providers.Grok, w.Kind == "prepaid":
		return true
	case provider == providers.Codex && (w.IsResetQuota() || w.PoolID == "code_review"):
		return true
	default:
		return w.IsMandatory()
	}
}

func payAsYouGo(provider string, windows []quota.Window) bool {
	if provider == providers.DeepSeek {
		return true
	}
	var prepaid bool
	for _, w := range windows {
		if w.Kind != "informational" && w.Kind != "prepaid" {
			return false
		}
		prepaid = prepaid || w.Kind == "prepaid"
	}
	return prepaid
}

func windowOrder(w quota.Window) int {
	switch w.ID {
	case "rolling_5h", "primary_5h", "requests_5h":
		return 0
	case "rolling_2h", "requests_2h", "daily", "requests_24h":
		return 1
	case "weekly", "secondary_7d", "requests_weekly":
		return 2
	case "monthly", "requests_monthly", "month_total", "month_code":
		return 3
	}
	if w.IsResetQuota() {
		return 4
	}
	switch w.ID {
	case "credits", "extra_credits", "extra_balance", "purchased_balance", "prepaid_balance", "purchased_usd":
		return 5
	}
	if w.Kind == "prepaid" {
		return 5
	}
	return 6
}

var (
	moneyText   = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?) ([A-Z]{3})$`)
	amountText  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
	currency    = regexp.MustCompile(`^[A-Z]{3}$`)
	opaquePool  = regexp.MustCompile(`(?i)^(?:[a-f0-9-]{16,}|(?:pool|quota|bucket)[._-][a-f0-9-]{8,})$`)
	gptWord     = regexp.MustCompile(`(?i)\bgpt\b`)
	apiWord     = regexp.MustCompile(`(?i)\bapi\b`)
	chineseHour = regexp.MustCompile(`(\d+)\s*小时(?:限额)?`)
	chineseDay  = regexp.MustCompile(`(\d+)\s*天(?:限额)?`)
)

func summary(s Subscription) string {
	switch s.Status {
	case quota.Stale:
		return "Refresh failed; showing last successful data"
	case quota.AuthRequired:
		return "Sign in or update credentials on the web"
	case quota.Error:
		return "Usage unavailable; see web for details"
	}
	funded, capped, limited := false, false, false
	base := make([]quota.Window, 0, len(s.Limits))
	for _, w := range s.Limits {
		funded = funded || w.Funded()
		capped = capped || (w.Kind == "spending_cap" && w.Status == quota.RateLimited)
		if w.IsMandatory() {
			base = append(base, w)
			limited = limited || w.Status == quota.RateLimited
		}
	}
	if s.Status == quota.RateLimited {
		switch {
		case capped:
			return "Account spending limit reached"
		case funded:
			return "Quota limited; check extra-use settings on the web"
		default:
			return "Available quota exhausted; waiting for update"
		}
	}
	status, _ := quota.Availability(base, nil)
	switch {
	case limited && status == quota.RateLimited && funded:
		return "Included quota exhausted; extra balance available"
	case limited:
		return "Some model pools limited; other pools available"
	default:
		return "Available quota; amounts and limits shown separately"
	}
}

func windowDisplay(w quota.Window) quota.Display {
	if len(w.DisplayAmount) > 48 {
		return quota.Display{ValueText: "See web for exact value", Kind: "text", Role: "quota"}
	}
	d := formatWindow(w)
	if !printableASCII(d.ValueText) || d.ValueText == "" {
		d = quota.Display{ValueText: "See web for details", Kind: "text", Role: "quota"}
	}
	informational := d.Role == "info"
	empty := d.Role == "balance" && !w.Blocking && w.Status == quota.RateLimited
	switch {
	case informational:
		d.StatusText = "Info"
	case empty:
		d.StatusText = "Empty"
	default:
		d.StatusText = map[quota.Status]string{
			quota.OK: "Available", quota.Stale: "Cached", quota.AuthRequired: "Sign in on the web",
			quota.RateLimited: "Limited", quota.Error: "Error",
		}[w.Status]
	}
	switch {
	case w.Status == quota.Error:
		d.Tone = "danger"
	case w.Status == quota.Stale || w.Status == quota.AuthRequired:
		d.Tone = "warning"
	case informational || empty:
		d.Tone = "neutral"
	case w.Status == quota.RateLimited:
		d.Tone = "danger"
	case w.Percent != nil && *w.Percent <= 4000:
		d.Tone = "warning"
	default:
		d.Tone = "success"
	}
	return d
}

func formatWindow(w quota.Window) quota.Display {
	role := "quota"
	switch w.Kind {
	case "prepaid":
		role = "balance"
	case "spending_cap":
		role = "spending_cap"
	case "informational":
		role = "info"
	default:
		if w.PoolID != "" {
			role = "model_quota"
		}
	}
	display := func(text, kind string) quota.Display {
		return quota.Display{ValueText: text, Kind: kind, Role: role}
	}
	if w.Unlimited {
		return display("Unlimited", "status")
	}
	exact := strings.TrimSpace(w.DisplayAmount)
	if w.Unit == "status" {
		switch {
		case exact == "已达上限":
			exact = "Limit reached"
		case exact == "未达上限":
			exact = "Within limit"
		case strings.HasPrefix(exact, "设置值 "):
			exact = "Setting: " + strings.TrimPrefix(exact, "设置值 ")
		}
		return display(bounded(exact, 64), "status")
	}
	if m := moneyText.FindStringSubmatch(exact); m != nil {
		d := display(exact, "amount")
		d.Amount, d.Currency = m[1], m[2]
		return d
	}
	number, numeric := quota.Decimal(exact)
	if !numeric && w.Unit == "cents" && w.Remaining != nil {
		number = big.NewRat(*w.Remaining, 100)
		numeric = true
	}
	if numeric && number.Sign() >= 0 {
		amount := quota.DecimalText(number)
		if len(amount) > 48 {
			return display("See web for exact value", "text")
		}
		unit := w.Unit
		switch unit {
		case "cents":
			unit = ""
		case "platform_units":
			unit = "units"
		}
		d := display(strings.TrimSpace(amount+" "+unit), "amount")
		d.Amount = amount
		return d
	}
	bp := w.Percent
	if bp == nil && w.Limit != nil && *w.Limit > 0 {
		remaining := w.Remaining
		if remaining == nil && w.Used != nil {
			remaining = quota.Ptr(max(0, *w.Limit-*w.Used))
		}
		if remaining != nil {
			bp = quota.Ptr(quota.BasisPoints(big.NewRat(*remaining, *w.Limit)))
		}
	}
	if bp != nil {
		if *bp == 0 && w.Status == quota.OK {
			return display("<0.01% left", "percent")
		}
		return display(quota.DecimalText(big.NewRat(*bp, 100))+"% left", "percent")
	}
	if exact != "" {
		return display(exact, "text")
	}
	count, suffix := w.Remaining, "left"
	if count == nil {
		count, suffix = w.Used, "used"
	}
	if count == nil {
		return display("See web for details", "text")
	}
	return display(bounded(strconv.FormatInt(*count, 10)+" "+w.Unit+" "+suffix, 64), "count")
}

type windowGroup struct{ title, pool string }

func groupKey(provider string, w quota.Window) windowGroup {
	switch {
	case provider == providers.Codex && w.IsResetQuota():
		return windowGroup{title: "Resets"}
	case w.Kind == "prepaid":
		if provider == providers.Codex || provider == providers.Grok {
			return windowGroup{title: "Balance"}
		}
		return windowGroup{title: "Balances"}
	case w.Kind == "spending_cap":
		return windowGroup{title: "Spending limits"}
	case w.Kind == "informational":
		return windowGroup{title: "Additional information"}
	default:
		return windowGroup{pool: w.PoolID}
	}
}

func groupTitles(provider string, retained []quota.Window) map[windowGroup]string {
	groups := make(map[windowGroup][]quota.Window)
	for _, w := range retained {
		key := groupKey(provider, w)
		groups[key] = append(groups[key], w)
	}
	titles := make(map[windowGroup]string, len(groups))
	for key, windows := range groups {
		title := key.title
		if title == "" {
			title = quotaGroupTitle(provider, key.pool, windows)
		}
		titles[key] = title
	}
	return titles
}

func quotaGroupTitle(provider, pool string, windows []quota.Window) string {
	name := map[string]string{providers.Codex: "Codex", providers.Kimi: "Kimi Coding Plan",
		providers.OpenCode: "OpenCode Go", providers.Ollama: "Ollama",
		providers.Grok: "Grok", providers.DeepSeek: "DeepSeek API"}[provider]
	if name == "" {
		name = "Usage quotas"
	}
	if provider == providers.Grok {
		return name
	}
	var best string
	for _, w := range windows {
		if !strings.Contains(w.Label, " / ") && !strings.HasPrefix(strings.ToLower(w.Label), strings.ToLower(name)) {
			continue
		}
		prefix, _, _ := strings.Cut(w.Label, " / ")
		candidate := englishName(prefix)
		if candidate != "" && (best == "" || len(candidate) < len(best) || (len(candidate) == len(best) && candidate < best)) {
			best = candidate
		}
	}
	for _, result := range []string{best, englishName(pool), name} {
		if result != "" {
			return result
		}
	}
	return "Quotas"
}

func englishName(label string) string {
	text := strings.TrimPrefix(asciiText(label), "models/")
	if !strings.ContainsAny(text, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") || strings.Contains(text, "/") || opaquePool.MatchString(text) {
		return ""
	}
	words := strings.Fields(strings.ReplaceAll(text, "_", " "))
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	title := gptWord.ReplaceAllString(strings.Join(words, " "), "GPT")
	return bounded(apiWord.ReplaceAllString(title, "API"), 48)
}

var standardLabels = map[string]string{
	"primary_5h": "5-hour limit", "secondary_7d": "Weekly limit", "rolling_5h": "5 hours",
	"weekly": "7 days", "monthly": "Monthly limit", "rolling_2h": "2 hours", "daily": "24 hours",
	"requests_2h": "2 hours", "requests_5h": "5 hours", "requests_24h": "24 hours",
	"requests_weekly": "7 days", "requests_monthly": "Monthly limit", "month_total": "Shared monthly quota",
	"month_code": "Monthly coding quota", "extra_balance": "Extra balance", "purchased_balance": "Purchased balance",
	"extra_spending_cap": "Extra spending cap", "credits": "Extra credits", "available_resets": "Available resets",
	"prepaid_balance": "Extra balance", "additional_usage_cap": "Extra spending cap",
}

func windowLabel(provider string, w quota.Window) string {
	switch {
	case w.ID == "monthly" && provider == providers.Ollama:
		return "Monthly balance"
	case w.ID == "prepaid_balance" && w.Unit == "platform_units":
		return "Extra balance (platform units)"
	case standardLabels[w.ID] != "":
		return standardLabels[w.ID]
	case w.Kind == "informational" && strings.HasSuffix(w.ID, "_granted"):
		return "Granted balance"
	case w.Kind == "informational" && strings.HasSuffix(w.ID, "_topup"):
		return "Purchased balance"
	case w.Kind == "prepaid" && w.Unit == "cents" && currency.MatchString(strings.ToUpper(w.ID)):
		return "Total balance"
	default:
		label := chineseHour.ReplaceAllString(w.Label, "${1} hours")
		label = chineseDay.ReplaceAllString(label, "${1} days")
		label = strings.NewReplacer("周限额", "7-day limit", "每周", "7-day limit", "月限额", "Monthly limit", "每月", "Monthly limit").Replace(label)
		label = bounded(asciiText(label), 48)
		if label != "" {
			return label
		}
		if w.Unlimited {
			return "Credits"
		}
		return "Usage limit"
	}
}

func asciiText(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '·':
			return '/'
		case r >= 0x20 && r <= 0x7e:
			return r
		default:
			return ' '
		}
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

func printableASCII(text string) bool {
	for i := range len(text) {
		if text[i] < 0x20 || text[i] > 0x7e {
			return false
		}
	}
	return true
}
