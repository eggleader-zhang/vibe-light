package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/quota"
)

const (
	SchemaVersion    = 2
	MaxSnapshotBytes = 16384
	MaxSubscriptions = 16
	MaxWindows       = 8
	maxWireTime      = 1<<32 - 1
)

type Snapshot struct {
	SchemaVersion int            `json:"schemaVersion"`
	ID            uint32         `json:"snapshotId"`
	GeneratedAt   int64          `json:"generatedAt"`
	Subscriptions []Subscription `json:"subscriptions"`
}

type Subscription struct {
	ProviderID     string         `json:"providerId"`
	AccountID      string         `json:"accountId"`
	Name           string         `json:"name"`
	Status         quota.Status   `json:"status"`
	Source         string         `json:"source"`
	LastUpdatedAt  int64          `json:"lastUpdatedAt"`
	Message        string         `json:"message,omitempty"`
	OmittedWindows int            `json:"omittedWindows,omitempty"`
	Limits         []quota.Window `json:"limits"`
}

func BuildSnapshot(records []store.Record, now time.Time) (Snapshot, error) {
	s := Snapshot{SchemaVersion: SchemaVersion, ID: 1, GeneratedAt: wireTime(now.Unix()),
		Subscriptions: make([]Subscription, 0, min(len(records), MaxSubscriptions))}
	for _, record := range records {
		if !record.Enabled {
			continue
		}
		s.Subscriptions = append(s.Subscriptions, project(record))
		if len(s.Subscriptions) == MaxSubscriptions {
			break
		}
	}
	for {
		// 预留最长的编号和时间戳，避免数字位数变化影响容量裁剪与内容指纹。
		probe := s
		probe.ID, probe.GeneratedAt = maxWireTime, maxWireTime
		payload, err := encode(probe)
		if err != nil {
			return Snapshot{}, err
		}
		if len(payload) <= MaxSnapshotBytes {
			return s, nil
		}
		index := 0
		for i := range s.Subscriptions {
			if len(s.Subscriptions[i].Limits) > len(s.Subscriptions[index].Limits) {
				index = i
			}
		}
		item := &s.Subscriptions[index]
		if len(item.Limits) == 0 {
			return Snapshot{}, fmt.Errorf("快照超过 %d 字节", MaxSnapshotBytes)
		}
		item.Limits = item.Limits[:len(item.Limits)-1]
		item.OmittedWindows = min(65535, item.OmittedWindows+1)
		item.Message = "Compact summary; see web for all quotas"
	}
}

func (s Snapshot) Encode() ([]byte, error) {
	payload, err := encode(s)
	if err != nil {
		return nil, err
	}
	if len(payload) > MaxSnapshotBytes {
		return nil, fmt.Errorf("快照超过 %d 字节", MaxSnapshotBytes)
	}
	return payload, nil
}

func (s Snapshot) Fingerprint() (string, error) {
	s.ID, s.GeneratedAt = 0, 0
	payload, err := s.Encode()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:]), nil
}

func encode(s Snapshot) ([]byte, error) {
	var buffer bytes.Buffer
	e := json.NewEncoder(&buffer)
	e.SetEscapeHTML(false)
	if err := e.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

func project(record store.Record) Subscription {
	state := record.State
	status := state.Status
	if status == "" {
		status = quota.AuthRequired
		if record.HasCredential {
			status = quota.Stale
		}
	}
	name := record.DisplayName
	if isDefaultAlias(record.ProviderID, name) && state.Meta.PlanName != "" {
		name = state.Meta.PlanName
	}
	source := bounded(asciiText(state.Meta.Source), 32)
	if source == "" {
		source = quota.Derived
	}
	sub := normalizeSubscription(Subscription{
		ProviderID: wireID(record.ProviderID, "provider"), AccountID: wireID(record.ID, "account"),
		Name: displayName(name, record.ProviderID), Status: wireStatus(status), Source: source,
		LastUpdatedAt: wireTime(state.LastSuccessAt), Limits: state.Windows,
	})
	sub.Message = summary(sub)
	sub.OmittedWindows = max(0, min(65535, len(sub.Limits)-MaxWindows))
	if sub.OmittedWindows > 0 {
		suffix := fmt.Sprintf("; showing %d/%d limits; see web", MaxWindows, len(sub.Limits))
		sub.Message = bounded(sub.Message, 96-len(suffix)) + suffix
	}
	retained := sub.Limits[:min(len(sub.Limits), MaxWindows)]
	titles := groupTitles(sub.ProviderID, retained)
	sub.Limits = make([]quota.Window, 0, len(retained))
	for i, w := range retained {
		sub.Limits = append(sub.Limits, projectWindow(sub.ProviderID, w, titles[groupKey(sub.ProviderID, w)], i < 2))
	}
	return sub
}

func projectWindow(provider string, w quota.Window, group string, overview bool) quota.Window {
	w.Status = wireStatus(w.Status)
	w.Used, w.Limit, w.Remaining = nonnegative(w.Used), nonnegative(w.Limit), nonnegative(w.Remaining)
	if w.Percent != nil {
		w.Percent = quota.Ptr(max(0, min(10000, *w.Percent)))
	}
	d := windowDisplay(w)
	if d.ValueText == "" || len(d.ValueText) > 64 {
		d.ValueText, d.Kind = "See web", "text"
	}
	if !amountText.MatchString(d.Amount) || len(d.Amount) > 64 {
		d.Amount, d.Currency = "", ""
	}
	if !currency.MatchString(d.Currency) {
		d.Currency = ""
	}
	d.Overview, d.GroupTitle = &overview, group
	w.Label = windowLabel(provider, w)
	w.ID = wireID(w.ID, "quota")
	if w.PoolID != "" {
		w.PoolID = wireID(w.PoolID, "pool")
	}
	w.Kind, w.Unit = bounded(asciiText(w.Kind), 24), bounded(asciiText(w.Unit), 16)
	if w.Kind == "" {
		w.Kind = "unknown"
	}
	if w.Unit == "" {
		w.Unit = "status"
	}
	if w.ResetAt != nil && (*w.ResetAt < 0 || *w.ResetAt > maxWireTime) {
		w.ResetAt = nil
	}
	w.Display, w.DisplayAmount = &d, ""
	return w
}

func nonnegative(n *int64) *int64 {
	if n != nil && *n < 0 {
		return nil
	}
	return n
}

func wireStatus(status quota.Status) quota.Status {
	switch status {
	case quota.OK, quota.Stale, quota.AuthRequired, quota.RateLimited, quota.Error:
		return status
	default:
		return quota.Error
	}
}

func wireTime(value int64) int64 { return max(0, min(maxWireTime, value)) }

func wireID(value, prefix string) string {
	if len(value) <= 40 && quota.Identifier.MatchString(value) {
		return value
	}
	return quota.StableID(prefix, value)
}

func bounded(value string, limit int) string {
	value = strings.ToValidUTF8(value, "")
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

var defaultAliases = map[string]string{
	"openai.codex": "ChatGPT / Codex", "kimi.coding_plan": "Kimi Coding Plan",
	"opencode.go": "OpenCode Go", "xai.grok": "Grok / SuperGrok",
	"ollama.cloud": "Ollama Cloud", "deepseek.api": "DeepSeek API",
}

func displayName(value, provider string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	value = bounded(strings.TrimSpace(value), 48)
	if value != "" {
		return value
	}
	if name := defaultAliases[provider]; name != "" {
		return name
	}
	return "AI Provider"
}

func isDefaultAlias(provider, value string) bool {
	base := defaultAliases[provider]
	if value == "" || value == base || (provider == "ollama.cloud" && value == "Ollama / Pro") {
		return true
	}
	if base == "" {
		return false
	}
	for _, name := range []string{base, "Ollama / Pro"} {
		if name != base && provider != "ollama.cloud" {
			continue
		}
		if tail, found := strings.CutPrefix(value, name+" "); found && tail != "" && strings.Trim(tail, "0123456789") == "" {
			return true
		}
	}
	return false
}
