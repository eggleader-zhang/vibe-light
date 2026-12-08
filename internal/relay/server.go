package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"home-hub-cloud/internal/auth"
	"home-hub-cloud/internal/model"
)

const (
	reportPath    = "/api/v1/devices/{deviceId}/report"
	sweepInterval = 5 * time.Second
)

type Server struct {
	config Config
	store  *store
}

func New(config Config) *Server {
	return &Server{config: config, store: newStore()}
}

// Serve 在关闭监听前取消请求上下文，使 SSE 能退出并释放订阅。
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	httpServer := &http.Server{
		Handler:           s.Handler(),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	swept := make(chan struct{})
	go func() {
		defer close(swept)
		s.RunExpiry(ctx)
	}()
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		deadline, release := context.WithTimeout(context.Background(), 5*time.Second)
		defer release()
		err := httpServer.Shutdown(deadline)
		if err != nil {
			err = errors.Join(err, httpServer.Close())
		}
		stopped <- err
	}()

	err := httpServer.Serve(listener)
	cancel()
	<-swept
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, <-stopped)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", only(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			OK bool `json:"ok"`
		}{OK: true})
	}))
	mux.HandleFunc(reportPath, only(http.MethodPut, s.report))
	mux.HandleFunc("/api/v1/devices", only(http.MethodGet, s.list))
	mux.HandleFunc("/api/v1/devices/{deviceId}", only(http.MethodGet, s.detail))
	mux.HandleFunc("/api/v1/stream/devices", only(http.MethodGet, s.stream))
	mux.HandleFunc("/api/v1/stream/devices/{deviceId}", only(http.MethodGet, s.stream))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "接口不存在")
	})

	viewToken := auth.NewToken(s.config.ViewToken)
	ingestToken := auth.NewToken(s.config.IngestToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path == "/api/v1" {
			want := viewToken
			if r.Method == http.MethodPut {
				if _, pattern := mux.Handler(r); pattern == reportPath {
					want = ingestToken
				}
			}
			if !want.Valid(r) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeError(w, http.StatusUnauthorized, "鉴权失败")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// RunExpiry 在统一服务中复用设备离线检查。
func (s *Server) RunExpiry(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.store.expire(now, s.config.DeviceTTL)
		}
	}
}

func (s *Server) DevicesWithAgents() DeviceDetails {
	return s.store.details()
}

// StreamDevicesWithAgents 向已鉴权的管理请求推送完整设备快照。
func (s *Server) StreamDevicesWithAgents(w http.ResponseWriter, r *http.Request) {
	s.streamSnapshots(w, r, "", func() any { return s.DevicesWithAgents() })
}

func only(method string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeError(w, http.StatusMethodNotAllowed, "请求方法不受支持")
			return
		}
		handler(w, r)
	}
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("deviceId")
	if !model.ValidDeviceID(id) {
		writeError(w, http.StatusBadRequest, "设备标识无效")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, model.MaxReportBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "上报内容超过 1 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, "无法读取上报内容")
		return
	}
	var report *model.Report
	if err := json.Unmarshal(data, &report); err != nil || report == nil {
		writeError(w, http.StatusBadRequest, "上报内容必须是合法的 JSON 对象")
		return
	}
	now := s.store.report(id, *report)
	writeJSON(w, http.StatusOK, struct {
		OK         bool  `json:"ok"`
		ServerTime int64 `json:"serverTime"`
	}{OK: true, ServerTime: now})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.list())
}

func (s *Server) detail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("deviceId")
	if !model.ValidDeviceID(id) {
		writeError(w, http.StatusBadRequest, "设备标识无效")
		return
	}
	snapshot, found := s.store.detail(id)
	if !found {
		writeError(w, http.StatusNotFound, "设备尚未上报")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("deviceId")
	if id != "" && !model.ValidDeviceID(id) {
		writeError(w, http.StatusBadRequest, "设备标识无效")
		return
	}
	s.streamSnapshots(w, r, id, func() any {
		if id == "" {
			return s.store.list()
		}
		snapshot, _ := s.store.detail(id)
		return snapshot
	})
}

func (s *Server) streamSnapshots(w http.ResponseWriter, r *http.Request, id string, snapshot func() any) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	updates, unsubscribe := s.store.subscribe(id)
	defer unsubscribe()
	defer func() {
		if r.Context().Err() != nil {
			_ = controller.SetWriteDeadline(time.Now())
		}
	}()

	sendSnapshot := func() error {
		data, err := json.Marshal(snapshot())
		if err != nil {
			return err
		}
		return flushFrame(w, controller, fmt.Sprintf("event: snapshot\ndata: %s\n\n", data))
	}
	if err := sendSnapshot(); err != nil {
		return
	}
	ping := time.NewTimer(s.config.SSEHeartbeat)
	defer ping.Stop()
	for r.Context().Err() == nil {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-updates:
			err = sendSnapshot()
		case <-ping.C:
			err = flushFrame(w, controller, ": ping\n\n")
		}
		if err != nil {
			return
		}
		ping.Reset(s.config.SSEHeartbeat)
	}
}

// 给每一帧设置写入期限，空闲时清除期限以保留长连接。
func flushFrame(w http.ResponseWriter, controller *http.ResponseController, frame string) error {
	err := controller.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := io.WriteString(w, frame); err != nil {
		return err
	}
	if err := controller.Flush(); err != nil {
		return err
	}
	_ = controller.SetWriteDeadline(time.Time{})
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: message})
}
