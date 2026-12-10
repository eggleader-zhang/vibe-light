package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"home-hub-cloud/internal/model"
)

const reportHeartbeat = 25 * time.Second

type daemon struct {
	config     Config
	endpoint   string
	logger     *log.Logger
	reschedule chan struct{}
	reportWake chan struct{}

	mu           sync.Mutex
	sessions     sessionTable
	updatedAt    int64
	lastReportAt int64
}

func RunDaemon(ctx context.Context, config Config, logger *log.Logger) error {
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
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	d.logger.Printf("本机代理已监听 %s", socket)
	return d.serve(ctx, listener, client)
}

func newDaemon(config Config, logger *log.Logger) (*daemon, error) {
	if logger == nil {
		logger = log.Default()
	}
	config.Token = strings.TrimSpace(config.Token)
	if config.Token == "" || strings.ContainsAny(config.Token, "\r\n\x00") {
		return nil, fmt.Errorf("请配置有效的上报 token")
	}
	endpoint, err := config.reportURL()
	if err != nil {
		return nil, err
	}

	config.DeviceName = model.CleanText(config.DeviceName, model.MaxDeviceName)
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
	w.WriteHeader(http.StatusNoContent)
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
	report, updatedAt, lastReportAt := d.snapshot()
	counts, agents := model.SummarizeAgents(report.Agents)
	status := StatusSnapshot{
		DeviceSnapshot: model.DeviceSnapshot{
			ServerTime: time.Now().Unix(),
			DeviceSummary: model.DeviceSummary{
				DeviceID: d.config.DeviceID, DeviceName: report.DeviceName, Online: true,
				State: counts.OnlineState(), Counts: counts, UpdatedAt: updatedAt,
			},
			Agents: agents,
		},
		LastReportAt: lastReportAt,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(status)
}

func (d *daemon) snapshot() (model.Report, int64, int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	agents := make([]model.Agent, 0, len(d.sessions))
	for _, entry := range d.sessions {
		if entry.agent.State != "" {
			agents = append(agents, entry.agent)
		}
	}
	return model.Report{DeviceName: d.config.DeviceName, Agents: agents}, d.updatedAt, d.lastReportAt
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
		if err := d.sendReport(ctx, client); err != nil {
			if ctx.Err() == nil {
				d.logger.Printf("上报失败，下次心跳或状态变化时重试：%v", err)
			}
		} else {
			d.mu.Lock()
			d.lastReportAt = time.Now().Unix()
			d.mu.Unlock()
		}
		timer.Reset(time.Until(next))
	}
}

func (d *daemon) sendReport(ctx context.Context, client *http.Client) error {
	report, _, _ := d.snapshot()
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, d.endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+d.config.Token)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("中转服务返回 HTTP %d", response.StatusCode)
	}
	return nil
}

func wake(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}
