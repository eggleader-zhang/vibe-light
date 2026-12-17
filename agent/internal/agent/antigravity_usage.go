package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"home-hub-cloud/agent/internal/model"
)

const (
	antigravityInterval  = 10 * time.Minute
	antigravityCooldown  = time.Minute
	antigravityStopDelay = 2 * time.Second
)

type antigravityReport struct {
	DeviceID     string          `json:"deviceId"`
	DeviceName   string          `json:"deviceName"`
	CLIVersion   string          `json:"cliVersion"`
	CapturedAt   int64           `json:"capturedAt"`
	AuthStatus   string          `json:"authStatus"`
	AccountEmail string          `json:"accountEmail"`
	RawUsage     json.RawMessage `json:"rawUsage"`
	ErrorMessage string          `json:"errorMessage"`
}

type antigravityResult struct {
	RecommendedIntervalSeconds int64  `json:"recommendedIntervalSeconds"`
	Matched                    bool   `json:"matched"`
	AccountID                  string `json:"accountId"`
	Applied                    bool   `json:"applied"`
	Status                     string `json:"status"`
}

func (r antigravityResult) interval() time.Duration {
	if r.RecommendedIntervalSeconds <= 0 {
		return antigravityInterval
	}
	return time.Duration(max(300, min(900, r.RecommendedIntervalSeconds))) * time.Second
}

type antigravityUsage struct {
	config Config
	runner agyRunner
	wake   chan struct{}

	mu     sync.Mutex
	status AntigravityStatus
	last   time.Time
	next   time.Time
	done   chan struct{}
}

func newAntigravityUsage(cfg Config, runner agyRunner) *antigravityUsage {
	u := &antigravityUsage{config: cfg, runner: runner, wake: make(chan struct{}, 1)}
	if !cfg.antigravityDisabled() {
		u.next = time.Now()
		u.status.Enabled = cfg.antigravityEnabled(false)
		u.status.NextSyncAt = u.next.Unix()
	}
	return u
}

func (u *antigravityUsage) snapshot() AntigravityStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// 冷却期内的 Stop 共用一个截止时间，后到的事件不能把已安排的采集推迟。
func (u *antigravityUsage) onStop(now time.Time) {
	if u.config.antigravityDisabled() {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	due := u.last.Add(antigravityCooldown)
	if !now.Before(due) {
		due = now.Add(antigravityStopDelay)
	}
	if u.next.IsZero() || due.Before(u.next) {
		u.next = due
		u.status.NextSyncAt = due.Unix()
		wake(u.wake)
	}
}

// 手动请求跳过冷却。若正在同步，则共用当次结果，避免并行启动多个 agy。
func (u *antigravityUsage) refresh(ctx context.Context) (AntigravityStatus, error) {
	if u.config.antigravityDisabled() {
		return u.snapshot(), nil
	}
	u.mu.Lock()
	if u.done == nil {
		u.done = make(chan struct{})
		u.next = time.Now()
		wake(u.wake)
	}
	done := u.done
	u.mu.Unlock()
	select {
	case <-ctx.Done():
		return AntigravityStatus{}, ctx.Err()
	case <-done:
		return u.snapshot(), nil
	}
}

// 定时、Hook 和手动刷新由同一个工作协程串行执行。锁只保护调度和状态快照。
func (u *antigravityUsage) run(ctx context.Context, client *http.Client) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-u.wake:
		}
		u.mu.Lock()
		now := time.Now()
		if u.next.After(now) {
			timer.Reset(time.Until(u.next))
			u.mu.Unlock()
			continue
		}
		u.last = now
		u.next = time.Time{}
		if u.done == nil {
			u.done = make(chan struct{})
		}
		u.status.LastAttemptAt = now.Unix()
		u.status.NextSyncAt = 0
		u.mu.Unlock()

		status, interval := u.syncOnce(ctx, client)
		u.mu.Lock()
		status.LastAttemptAt = now.Unix()
		if status.LastSuccessAt == 0 {
			status.LastSuccessAt = u.status.LastSuccessAt
		}
		// 采集期间也可能收到 Stop，保留它安排的提前刷新。
		if u.next.IsZero() {
			u.next = time.Now().Add(interval)
		}
		status.NextSyncAt = u.next.Unix()
		u.status = status
		close(u.done)
		u.done = nil
		timer.Reset(time.Until(u.next))
		u.mu.Unlock()
	}
}

func (u *antigravityUsage) syncOnce(parent context.Context, client *http.Client) (AntigravityStatus, time.Duration) {
	cfg := u.config
	if cfg.antigravityDisabled() {
		return AntigravityStatus{}, 0
	}
	path, installed := resolveAgyBinary(cfg.AgyBinPath)
	status := AntigravityStatus{
		Enabled: cfg.antigravityEnabled(installed), CLIInstalled: installed, CLIPath: cfg.publicText(path),
	}
	if !installed {
		if status.Enabled {
			status.LastError = "未找到 agy，请检查安装路径"
		}
		return status, antigravityInterval
	}

	// 首次采集可能较慢，发现 CLI 后即可在本机显示已启用。
	u.mu.Lock()
	u.status.Enabled = status.Enabled
	u.status.CLIInstalled = installed
	u.status.CLIPath = status.CLIPath
	u.mu.Unlock()

	// 预留上报和本机响应时间，即使多个命令先后超时也能在写入截止时间前返回。
	ctx, cancel := context.WithTimeout(parent, 23*time.Second)
	defer cancel()
	cliCtx, stopCLI := context.WithTimeout(ctx, 18*time.Second)
	defer stopCLI()
	version, err := readAgyVersion(cliCtx, u.runner, path)
	if err != nil {
		status.LastError = err.Error()
		return status, antigravityInterval
	}
	status.CLIVersion = cfg.publicText(version)
	status.VersionSupported = supportsAgyUsage(version)
	if !status.VersionSupported {
		status.LastError = "agy 版本过低，请升级至 " + agyMinVersion + " 或更高版本"
		return status, antigravityInterval
	}

	status.AuthStatus, status.AccountEmail, err = readAgyLogin(cliCtx, u.runner, path)
	status.AccountEmail = cfg.publicText(status.AccountEmail)
	var raw json.RawMessage
	if status.AuthStatus == "signed_in" {
		raw, err = readAgyUsage(cliCtx, u.runner, path)
	}
	if err != nil {
		status.AuthStatus = "error"
		status.LastError = cfg.publicText(err.Error())
	}
	report := antigravityReport{
		DeviceID: cfg.publicText(cfg.DeviceID), DeviceName: cfg.publicText(cfg.DeviceName),
		CLIVersion: status.CLIVersion, CapturedAt: time.Now().Unix(),
		AuthStatus: status.AuthStatus, AccountEmail: status.AccountEmail,
		RawUsage: raw, ErrorMessage: status.LastError,
	}
	endpoint, err := cfg.antigravityReportURL()
	if err != nil {
		status.LastError = err.Error()
		return status, antigravityInterval
	}
	var result antigravityResult
	if _, _, err := putJSONReport(ctx, client, endpoint, cfg.Token, report, &result); err != nil {
		status.LastError = cfg.publicText(err.Error())
		return status, antigravityInterval
	}
	status.Matched = result.Matched
	status.AccountID = model.CleanText(cfg.publicText(result.AccountID), 128)
	if status.LastError == "" {
		status.LastSuccessAt = time.Now().Unix()
	}
	return status, result.interval()
}
