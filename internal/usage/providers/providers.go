package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"home-hub-cloud/internal/usage/quota"
)

const (
	Codex    = "openai.codex"
	Kimi     = "kimi.coding_plan"
	OpenCode = "opencode.go"
	Grok     = "xai.grok"
	Ollama   = "ollama.cloud"
	DeepSeek = "deepseek.api"

	TokenMode   = "token"
	OAuthMode   = "oauth"
	China       = "china"
	Global      = "global"
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
)

type Credentials struct {
	Token        string `json:"token,omitempty"`
	AccessToken  string `json:"accessToken,omitempty"`
	RefreshToken string `json:"refreshToken,omitempty"`
	IDToken      string `json:"idToken,omitempty"`
	AccountID    string `json:"accountId,omitempty"`
	PlanType     string `json:"planType,omitempty"`
	Region       string `json:"region,omitempty"`
	OrgID        string `json:"orgId,omitempty"`
	ExpiresAt    int64  `json:"expiresAt,omitempty"`
}

type SaveCredential func(Credentials) error

type Descriptor struct {
	ID          string
	Name        string
	DefaultMode string
	Token       bool
	Source      string
}

type Provider interface {
	Descriptor() Descriptor
	Fetch(context.Context, *http.Client, Credentials, SaveCredential) (quota.Result, error)
}

type DeviceProvider interface {
	StartDevice(context.Context, *http.Client, string) (DeviceCode, error)
	PollDevice(context.Context, *http.Client, DeviceCode) (PollResult, error)
}

type OrgProvider interface {
	ListOrgs(context.Context, *http.Client, Credentials) ([]Org, error)
}

type DeviceCode struct {
	Code, UserCode                           string
	VerificationURL, VerificationURLComplete string
	Region                                   string
	Interval, ExpiresIn                      int64
}

type PollStatus string

const (
	Pending    PollStatus = "pending"
	SlowDown   PollStatus = "slow_down"
	Denied     PollStatus = "denied"
	Expired    PollStatus = "expired"
	Authorized PollStatus = "authorized"
)

type PollResult struct {
	Status     PollStatus
	Credential Credentials
}

type Org struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Endpoints struct {
	UsageBase       string
	AuthBase        string
	GlobalUsageBase string
	GlobalAuthBase  string
}

type Options struct {
	Endpoints    map[string]Endpoints
	Now          func() time.Time
	KimiDeviceID string
	Version      string
}

func New(options Options) map[string]Provider {
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Version == "" {
		options.Version = "1.0.0"
	}
	return map[string]Provider{
		Codex: newCodex(options), Kimi: newKimi(options), OpenCode: newOpenCode(options),
		Grok: newGrok(options), Ollama: newOllama(options), DeepSeek: newDeepSeek(options),
	}
}

type adapter struct {
	desc Descriptor
	http *providerHTTP
}

func (a adapter) Descriptor() Descriptor { return a.desc }

func (a adapter) result(plan, planType string, windows []quota.Window) quota.Result {
	status, explanation := quota.Availability(windows, nil)
	return quota.Result{Status: status, Message: explanation, Windows: windows,
		Meta: quota.Metadata{PlanName: plan, PlanType: planType, Source: a.desc.Source}}
}

func makeAdapter(d Descriptor, options Options, limit int64) adapter {
	return adapter{desc: d, http: newProviderHTTP(options, limit)}
}

func validCredential(value string) bool {
	return value != "" && !strings.ContainsAny(value, "\x00\r\n")
}

func ValidateManual(token string) bool {
	return len(token) <= 8192 && validCredential(token) && strings.TrimSpace(token) == token
}

func NormalizeRegion(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", China:
		return China, true
	case Global:
		return Global, true
	default:
		return "", false
	}
}

type FailureKind string

const (
	CredentialMissing FailureKind = "missing_credential"
	Unauthorized      FailureKind = "unauthorized"
	Forbidden         FailureKind = "forbidden"
	Reauthorize       FailureKind = "reauthorize"
	Entitlement       FailureKind = "entitlement"
	Throttled         FailureKind = "throttled"
	Upgrade           FailureKind = "upgrade_required"
	Network           FailureKind = "network"
	InvalidResponse   FailureKind = "invalid_response"
	Service           FailureKind = "service"
	Persistence       FailureKind = "persistence"
)

type Failure struct {
	Kind       FailureKind
	HTTPStatus int
	RetryAfter time.Duration
}

func (e *Failure) Error() string {
	switch e.Kind {
	case CredentialMissing:
		return "请登录供应商或配置凭据"
	case Unauthorized:
		return "供应商凭据无效或已过期，请更新授权"
	case Forbidden:
		return "供应商拒绝当前工作区或凭据的访问权限"
	case Reauthorize:
		return "供应商拒绝当前工作区的访问权限，请重新授权"
	case Entitlement:
		return "当前账号没有可用的订阅或计费权限"
	case Throttled:
		return "供应商暂时限制查询频率"
	case Upgrade:
		return "供应商要求更新客户端（HTTP 426）"
	case Network:
		return "供应商网络请求失败"
	case InvalidResponse:
		return "供应商返回的数据不符合契约"
	case Persistence:
		return "无法保存更新后的授权"
	default:
		return fmt.Sprintf("供应商请求失败（HTTP %d）", e.HTTPStatus)
	}
}

func failure(kind FailureKind) error { return &Failure{Kind: kind} }

func IsFailure(err error, kind FailureKind) bool {
	var value *Failure
	return errors.As(err, &value) && value.Kind == kind
}

func Refresh(ctx context.Context, client *http.Client, credential Credentials, save SaveCredential,
	now time.Time, early int64, refresh func(context.Context, *http.Client, Credentials) (Credentials, error),
	fetch func(context.Context, *http.Client, Credentials) (quota.Result, error),
) (quota.Result, error) {
	if !validCredential(credential.AccessToken) {
		return quota.Result{}, failure(CredentialMissing)
	}
	renew := func() error {
		if !validCredential(credential.RefreshToken) || save == nil {
			return failure(CredentialMissing)
		}
		fresh, err := refresh(ctx, client, credential)
		if err != nil {
			return err
		}
		// 调用者负责在返回前提交事务。后续请求只能使用已经持久化的令牌。
		if err := save(fresh); err != nil {
			return failure(Persistence)
		}
		credential = fresh
		return nil
	}
	if credential.ExpiresAt > 0 && credential.ExpiresAt <= now.Unix()+early {
		if err := renew(); err != nil {
			return quota.Result{}, err
		}
	}
	result, err := fetch(ctx, client, credential)
	if !IsFailure(err, Unauthorized) {
		return result, err
	}
	if err := renew(); err != nil {
		return quota.Result{}, err
	}
	return fetch(ctx, client, credential)
}

func withDefault(value, fallback string) string {
	if value != "" {
		return strings.TrimRight(value, "/")
	}
	return fallback
}
