package quota

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

type Status string

const (
	OK           Status = "ok"
	Stale        Status = "stale"
	AuthRequired Status = "auth_required"
	RateLimited  Status = "rate_limited"
	Error        Status = "error"

	OfficialAPI = "official_api"
	Vendor      = "vendor_client_protocol"
	Derived     = "derived"
)

type Window struct {
	ID            string   `json:"windowId"`
	Label         string   `json:"label"`
	Kind          string   `json:"windowKind"`
	Used          *int64   `json:"used,omitempty"`
	Limit         *int64   `json:"limit,omitempty"`
	Remaining     *int64   `json:"remaining,omitempty"`
	Unit          string   `json:"unit"`
	Percent       *int64   `json:"percentRemainingBp,omitempty"`
	ResetAt       *int64   `json:"resetAt,omitempty"`
	Status        Status   `json:"status"`
	Exceeded      *bool    `json:"exceeded,omitempty"`
	PoolID        string   `json:"poolId,omitempty"`
	Blocking      bool     `json:"isBlocking"`
	Unlimited     bool     `json:"isUnlimited"`
	Display       *Display `json:"display,omitempty"`
	DisplayAmount string   `json:"displayAmount,omitempty"`
}

type Display struct {
	ValueText  string `json:"valueText"`
	Kind       string `json:"kind,omitempty"`
	Role       string `json:"role,omitempty"`
	Amount     string `json:"amount,omitempty"`
	Currency   string `json:"currency,omitempty"`
	StatusText string `json:"statusText,omitempty"`
	Tone       string `json:"tone,omitempty"`
	Overview   *bool  `json:"overview,omitempty"`
	GroupTitle string `json:"groupTitle,omitempty"`
}

type Metadata struct {
	PlanName string `json:"planName,omitempty"`
	PlanType string `json:"planType,omitempty"`
	Source   string `json:"source,omitempty"`
}

type Result struct {
	Status     Status
	Message    string
	Windows    []Window
	Meta       Metadata
	MeasuredAt int64
}

func Ptr[T any](value T) *T { return &value }

var (
	Identifier = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	idRuns     = regexp.MustCompile(`[^a-z0-9]+`)
	decimal    = regexp.MustCompile(`^([+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+))(?:[eE]([+-]?[0-9]+))?$`)
)

func StableID(prefix, identity string) string {
	readable := strings.Trim(idRuns.ReplaceAllString(strings.ToLower(identity), "_"), "_")
	readable = strings.TrimRight(readable[:min(len(readable), 14)], "_")
	if readable == "" {
		readable = "pool"
	}
	hash := sha256.Sum256([]byte(identity))
	return prefix[:min(len(prefix), 12)] + "_" + readable + "_" + hex.EncodeToString(hash[:5])
}

func Decimal(value string) (*big.Rat, bool) {
	if len(value) > 128 {
		return nil, false
	}
	parts := decimal.FindStringSubmatch(value)
	if parts == nil {
		return nil, false
	}
	if parts[2] != "" {
		exponent, err := strconv.Atoi(parts[2])
		if err != nil || exponent < -128 || exponent > 128 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(value)
}

func DecimalText(value *big.Rat) string {
	places, _ := value.FloatPrec()
	return value.FloatString(places)
}

func ScaledInt(value *big.Rat, factor int64, round bool) (int64, bool) {
	if value.Sign() < 0 {
		return 0, false
	}
	numerator := new(big.Int).Mul(value.Num(), big.NewInt(factor))
	remainder := new(big.Int)
	numerator.QuoRem(numerator, value.Denom(), remainder)
	if round && remainder.Lsh(remainder, 1).Cmp(value.Denom()) >= 0 {
		numerator.Add(numerator, big.NewInt(1))
	}
	return numerator.Int64(), numerator.IsInt64()
}

func BasisPoints(ratio *big.Rat) int64 {
	if ratio.Sign() <= 0 {
		return 0
	}
	if ratio.Cmp(big.NewRat(1, 1)) >= 0 {
		return 10000
	}
	value, _ := ScaledInt(ratio, 10000, true)
	return value
}

func PercentWindow(id, label, kind string, usedRatio *big.Rat, reset *int64, limited bool) Window {
	used := BasisPoints(usedRatio)
	remaining := int64(10000) - used
	status := OK
	if limited {
		status = RateLimited
	}
	return Window{
		ID: id, Label: label, Kind: kind, Unit: "basis_points", Status: status, Blocking: true,
		Used: &used, Limit: Ptr(int64(10000)), Remaining: &remaining, Percent: &remaining, ResetAt: reset, Exceeded: &limited,
	}
}

func (w Window) IsResetQuota() bool {
	return w.ID == "available_resets" || w.ID == "reset_cards" || w.ID == "reset_credits" ||
		w.Unit == "resets" || w.Unit == "cards"
}

func (w Window) IsMandatory() bool {
	return w.Blocking && w.Kind != "prepaid" && w.Kind != "spending_cap" && w.Kind != "informational"
}

func (w Window) Funded() bool {
	if w.Kind != "prepaid" {
		return false
	}
	if w.Unlimited {
		return true
	}
	if w.Status != OK {
		return false
	}
	amount, _, _ := strings.Cut(w.DisplayAmount, " ")
	if number, ok := Decimal(amount); ok {
		return number.Sign() > 0
	}
	return w.Remaining != nil && *w.Remaining > 0
}

func Availability(windows []Window, overage *bool) (Status, string) {
	var mandatory, wallets int
	var sharedBlocked, funded, capped bool
	pools := make(map[string]bool)
	for _, window := range windows {
		switch {
		case window.IsMandatory():
			mandatory++
			blocked := window.Status == RateLimited
			if window.PoolID == "" {
				sharedBlocked = sharedBlocked || blocked
			} else {
				pools[window.PoolID] = pools[window.PoolID] || blocked
			}
		case window.Kind == "prepaid":
			wallets++
			funded = funded || window.Funded()
		case window.Kind == "spending_cap":
			capped = capped || window.Status == RateLimited
		}
	}
	blockedPools := 0
	for _, blocked := range pools {
		if blocked {
			blockedPools++
		}
	}
	if sharedBlocked || (len(pools) != 0 && blockedPools == len(pools)) {
		switch {
		case funded && overage != nil && *overage && !capped:
			return OK, "套餐内额度已用完，可使用额外余额"
		case capped:
			return RateLimited, "额外消费已达到本月上限"
		case funded && overage != nil && !*overage:
			return RateLimited, "套餐内额度已用完，额外余额自动使用未启用"
		case funded:
			return RateLimited, "套餐内额度已用完，仍有额外余额；使用条件请以官网设置为准"
		default:
			return RateLimited, "套餐内额度已用完，请等待重置"
		}
	}
	if mandatory == 0 {
		switch {
		case wallets == 0:
			return Error, "未取得可判断服务可用性的额度"
		case capped:
			return RateLimited, "额外消费已达到本月上限"
		case !funded:
			return RateLimited, "可用余额已用完"
		}
	}
	if blockedPools > 0 {
		return OK, "部分模型额度已用完，其他额度池仍可用"
	}
	return OK, ""
}
