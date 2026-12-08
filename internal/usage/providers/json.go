package providers

import (
	"bytes"
	"encoding/json"
	"io"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"

	"home-hub-cloud/internal/usage/quota"
)

type object map[string]any

func decodeObject(data []byte) (object, error) {
	var value object
	if err := decodeJSON(data, &value); err != nil || value == nil {
		return nil, failure(InvalidResponse)
	}
	return value, nil
}

func decodeJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(value); err != nil || decoder.Decode(new(any)) != io.EOF {
		return failure(InvalidResponse)
	}
	return nil
}

func asObject(value any) object {
	result, _ := value.(map[string]any)
	return object(result)
}

func (o object) first(names ...string) any {
	for _, key := range names {
		if value := o[key]; value != nil {
			return value
		}
	}
	return nil
}

func (o object) obj(names ...string) object {
	for _, key := range names {
		if value := asObject(o[key]); value != nil {
			return value
		}
	}
	return nil
}

func scalar(value any) string {
	switch value := value.(type) {
	case string:
		return strings.TrimSpace(value)
	case json.Number:
		return string(value)
	default:
		return ""
	}
}

func (o object) text(names ...string) string {
	for _, key := range names {
		if value := scalar(o[key]); value != "" {
			return value
		}
	}
	return ""
}

func (o object) array(names ...string) []any {
	for _, name := range names {
		if value, ok := o[name].([]any); ok {
			return value
		}
	}
	return nil
}

func (o object) bool(key string) *bool {
	value, ok := o[key].(bool)
	if !ok {
		return nil
	}
	return &value
}

func (o object) truth(key string) bool {
	value, _ := o[key].(bool)
	return value
}

func (o object) integer(names ...string) *int64 {
	value, err := strconv.ParseInt(scalar(o.first(names...)), 10, 64)
	if err != nil {
		return nil
	}
	return &value
}

func (o object) whole(fallback int64, names ...string) int64 {
	if value := o.integer(names...); value != nil {
		return *value
	}
	return fallback
}

func (o object) number(names ...string) (*big.Rat, error) {
	value := o.first(names...)
	if value == nil {
		return nil, nil
	}
	parsed, ok := quota.Decimal(scalar(value))
	if !ok {
		return nil, failure(InvalidResponse)
	}
	return parsed, nil
}

func (o object) epoch(milliseconds bool, names ...string) *int64 {
	value := scalar(o.first(names...))
	if number, err := strconv.ParseInt(value, 10, 64); err == nil {
		if milliseconds && (number >= 1_000_000_000_000 || number <= -1_000_000_000_000) {
			number /= 1000
		}
		return &number
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return quota.Ptr(parsed.Unix())
	}
	return nil
}

func prefer(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func tokenFields(o object) Credentials {
	return Credentials{AccessToken: o.text("access_token"), RefreshToken: o.text("refresh_token"), IDToken: o.text("id_token")}
}

func mergeTokens(previous, fresh Credentials) Credentials {
	previous.AccessToken = prefer(fresh.AccessToken, previous.AccessToken)
	previous.RefreshToken = prefer(fresh.RefreshToken, previous.RefreshToken)
	previous.IDToken = prefer(fresh.IDToken, previous.IDToken)
	return previous
}

func oauthPoll(o object) PollStatus {
	switch strings.ToLower(o.text("error")) {
	case "authorization_pending":
		return Pending
	case "slow_down":
		return SlowDown
	case "access_denied":
		return Denied
	case "expired_token":
		return Expired
	default:
		return ""
	}
}

func formDevice(o object, base string, allowed func(string) bool, path string, lifetime, interval int64) (DeviceCode, error) {
	code := DeviceCode{Code: o.text("device_code"), UserCode: o.text("user_code"), Interval: interval, ExpiresIn: lifetime}
	if !validCredential(code.Code) || !validCredential(code.UserCode) {
		return DeviceCode{}, failure(InvalidResponse)
	}
	var err error
	if raw := o.text("verification_uri_complete"); raw != "" {
		code.VerificationURLComplete, err = verificationURL(raw, base, allowed, path)
		if err != nil {
			return DeviceCode{}, err
		}
	}
	if raw := o.text("verification_uri", "verification_url"); raw != "" {
		code.VerificationURL, err = verificationURL(raw, base, allowed, path)
		if err != nil {
			return DeviceCode{}, err
		}
	} else if code.VerificationURLComplete != "" {
		u, _ := url.Parse(code.VerificationURLComplete)
		u.RawQuery, u.ForceQuery = "", false
		code.VerificationURL = u.String()
	}
	if code.VerificationURL == "" {
		return DeviceCode{}, failure(InvalidResponse)
	}
	return code, nil
}

func money(id, label, amountCurrency, kind string, amount, limit *big.Rat, reset *int64, blocking bool) (quota.Window, error) {
	cents, ok := quota.ScaledInt(amount, 100, false)
	if !ok {
		return quota.Window{}, failure(InvalidResponse)
	}
	limited := amount.Sign() == 0
	status := quota.OK
	if limited {
		status = quota.RateLimited
	}
	w := quota.Window{
		ID: id, Label: label, Kind: kind, Unit: "cents", Status: status, Blocking: blocking,
		Remaining: &cents, Exceeded: &limited, ResetAt: reset,
		DisplayAmount: quota.DecimalText(amount) + " " + strings.ToUpper(amountCurrency),
	}
	if limit != nil && limit.Sign() > 0 {
		cents, ok := quota.ScaledInt(limit, 100, false)
		if !ok {
			return quota.Window{}, failure(InvalidResponse)
		}
		w.Limit = &cents
		w.Percent = quota.Ptr(quota.BasisPoints(new(big.Rat).Quo(amount, limit)))
	}
	return w, nil
}
