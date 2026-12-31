package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"home-hub-cloud/agent/internal/model"
)

const reportHeartbeat = 25 * time.Second

type daemon struct {
	config     Config
	endpoint   string
	logger     *log.Logger
	reschedule chan struct{}
	reportWake chan struct{}
	usage      *antigravityUsage

	mu         sync.Mutex
	sessions   sessionTable
	updatedAt  int64
	lastReport reportState
}

type reportState struct {
	successAt int64
	connected bool
	latencyMs int64
	lastError string
}

func RunDaemon(ctx context.Context, config Config, logger *log.Logger) error {
	return RunDesktopDaemon(ctx, config, logger, nil, nil)
}

// RunDesktopDaemon 可选地接收父进程的只读状态查询。命令行和服务启动方式保持原样。
func RunDesktopDaemon(ctx context.Context, config Config, logger *log.Logger, input io.Reader, output io.Writer) error {
	d, err := newDaemon(config, logger)
	if err != nil {
		return err
	}
	socket, err := absoluteSocket(config.SocketPath)
	if err != nil {
		return err
	}
	listener, err := listenLocal(socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	client := reportClient(5 * time.Second)
	defer client.CloseIdleConnections()
	d.usage = newAntigravityUsage(d.config, agyExec{proxyURL: d.config.AgyProxyURL})
	d.logger.Printf("本机代理已监听 %s", d.config.publicText(socket))
	if input != nil && output != nil {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			defer cancel()
			d.statusPipe(ctx, input, output)
		}()
		return d.serve(ctx, listener, client)
	}
	return d.serve(ctx, listener, client)
}

func newDaemon(config Config, logger *log.Logger) (*daemon, error) {
	if logger == nil {
		logger = log.Default()
	}
	endpoint, err := config.prepareReport()
	if err != nil {
		return nil, err
	}

	return &daemon{
		config: config, endpoint: endpoint, logger: logger,
		reschedule: make(chan struct{}, 1), reportWake: make(chan struct{}, 1),
		sessions: make(sessionTable), updatedAt: time.Now().Unix(),
	}, nil
}

func (d *daemon) serve(ctx context.Context, listener *localListener, client *http.Client) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", d.receiveEvent)
	mux.HandleFunc("GET /status", d.receiveStatus)
	if d.usage != nil {
		mux.HandleFunc("POST /antigravity/refresh", d.receiveAntigravityRefresh)
	}
	server := &http.Server{
		Handler:           listener.handler(mux),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       2 * time.Second,
		WriteTimeout:      2 * time.Second,
		IdleTimeout:       5 * time.Second,
		ErrorLog:          d.logger,
	}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		d.runTimers(ctx)
	}()
	go func() {
		defer workers.Done()
		d.runReports(ctx, client, reportHeartbeat)
	}()
	if d.usage != nil && !d.config.antigravityDisabled() {
		workers.Add(1)
		go func() {
			defer workers.Done()
			d.usage.run(ctx, client)
		}()
	}
	if dir := d.config.dshSessionsDir(); dir != "" {
		workers.Add(1)
		go func() {
			defer workers.Done()
			watcher := dshWatcher{dir: dir, publish: d.receiveDSH}
			watcher.run(ctx, dshPollInterval)
		}()
	}
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		deadline, release := context.WithTimeout(context.Background(), 2*time.Second)
		defer release()
		err := server.Shutdown(deadline)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		stopped <- err
	}()

	err := server.Serve(listener)
	cancel()
	workers.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, <-stopped)
}

func (d *daemon) receiveEvent(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, eventLimit))
	if err != nil {
		http.Error(w, "无法读取 Hook 事件", http.StatusBadRequest)
		return
	}
	var event Event
	if err := json.Unmarshal(data, &event); err != nil {
		http.Error(w, "Hook 事件 JSON 无效", http.StatusBadRequest)
		return
	}
	event = event.clean()
	if event.SessionID == "" || !event.supported() {
		http.Error(w, "Hook 事件或会话标识无效", http.StatusBadRequest)
		return
	}

	d.mu.Lock()
	now := time.Now()
	changed := d.sessions.apply(event, now)
	if changed {
		d.updatedAt = now.Unix()
	}
	d.mu.Unlock()
	if changed {
		wake(d.reportWake)
	}
	wake(d.reschedule)
	if d.usage != nil && event.Harness == Antigravity && event.Name == stop {
		d.usage.onStop(now)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *daemon) receiveAntigravityRefresh(w http.ResponseWriter, r *http.Request) {
	// 只有此请求需要等待 CLI 和中转服务，其他本机接口仍沿用两秒的写超时。
	err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(25 * time.Second))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		http.Error(w, "无法设置刷新超时", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	defer cancel()
	status, err := d.usage.refresh(ctx)
	if err != nil {
		http.Error(w, "等待 Antigravity 余量同步超时或已取消", http.StatusGatewayTimeout)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(status)
}

func (d *daemon) receiveDSH(update dshUpdate) {
	d.mu.Lock()
	now := time.Now()
	changed := d.sessions.applyDSH(update, now)
	if changed {
		d.updatedAt = now.Unix()
	}
	d.mu.Unlock()
	if changed {
		wake(d.reportWake)
	}
	wake(d.reschedule)
}

func (d *daemon) receiveStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(d.statusSnapshot())
}

func (d *daemon) statusSnapshot() StatusSnapshot {
	report, updatedAt, last := d.snapshot()
	counts, agents := model.SummarizeAgents(report.Agents)
	status := StatusSnapshot{
		DeviceSnapshot: model.DeviceSnapshot{
			ServerTime: time.Now().Unix(),
			DeviceSummary: model.DeviceSummary{
				DeviceID: d.config.publicText(d.config.DeviceID), DeviceName: report.DeviceName, Online: true,
				State: counts.OnlineState(), Counts: counts, UpdatedAt: updatedAt,
			},
			Agents: agents,
		},
		LastReportAt: last.successAt, Connected: last.connected, LastLatencyMs: last.latencyMs,
		LastError: last.lastError, RelayURL: d.config.publicText(d.config.RelayURL),
	}
	if d.usage != nil {
		snapshot := d.usage.snapshot()
		status.Antigravity = &snapshot
	}
	return status
}

func (d *daemon) snapshot() (model.Report, int64, reportState) {
	d.mu.Lock()
	agents := make([]model.Agent, 0, len(d.sessions))
	for _, entry := range d.sessions {
		if entry.agent.State != "" {
			agents = append(agents, entry.agent)
		}
	}
	updatedAt, last := d.updatedAt, d.lastReport
	d.mu.Unlock()
	for i := range agents {
		a := &agents[i]
		a.SessionID = d.config.publicText(a.SessionID)
		a.Project = d.config.publicText(a.Project)
		a.Title = d.config.publicText(a.Title)
		a.Detail = d.config.publicText(a.Detail)
	}
	return model.Report{DeviceName: d.config.publicText(d.config.DeviceName), Agents: agents}, updatedAt, last
}

func (d *daemon) runTimers(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for ctx.Err() == nil {
		d.mu.Lock()
		now := time.Now()
		changed, next := d.sessions.advance(now)
		if changed {
			d.updatedAt = now.Unix()
		}
		d.mu.Unlock()
		if changed {
			wake(d.reportWake)
		}
		var due <-chan time.Time
		if next.IsZero() {
			timer.Stop()
		} else {
			timer.Reset(time.Until(next))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-due:
		case <-d.reschedule:
		}
	}
}

// 上报串行发送。网络请求期间积累的变更合并为下一次最新快照。
func (d *daemon) runReports(ctx context.Context, client *http.Client, interval time.Duration) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-d.reportWake:
		}
		next := time.Now().Add(interval)
		if err := d.sendReport(ctx, client); err != nil && ctx.Err() == nil {
			d.logger.Printf("上报失败，下次心跳或状态变化时重试：%v", err)
		}
		timer.Reset(time.Until(next))
	}
}

func (d *daemon) sendReport(ctx context.Context, client *http.Client) error {
	report, _, _ := d.snapshot()
	_, latency, err := putReport(ctx, client, d.endpoint, d.config.Token, report)
	// 同步更新一次请求的所有观测字段，失败时保留最近成功上报的时间。
	d.mu.Lock()
	d.lastReport.latencyMs = latency
	d.lastReport.connected = err == nil
	if err == nil {
		d.lastReport.successAt = time.Now().Unix()
		d.lastReport.lastError = ""
	} else {
		d.lastReport.lastError = err.Error()
	}
	d.mu.Unlock()
	return err
}

func wake(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}
