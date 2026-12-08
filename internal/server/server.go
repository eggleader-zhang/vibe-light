package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"home-hub-cloud/internal/auth"
	"home-hub-cloud/internal/config"
	hubcrypto "home-hub-cloud/internal/crypto"
	"home-hub-cloud/internal/outbound"
	"home-hub-cloud/internal/relay"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage"
	"home-hub-cloud/internal/usage/providers"

	"github.com/google/uuid"
)

type Options struct {
	Providers      map[string]providers.Provider
	Upstream       providers.Options
	Client         usage.ClientFactory
	PhaseHeartbeat time.Duration
	OAuthPollUnit  time.Duration
	Now            func() time.Time
}

type Server struct {
	ctx        context.Context
	cancel     context.CancelFunc
	shutdown   sync.Once
	repo       *store.Store
	usage      *usage.Coordinator
	oauth      *usage.OAuthManager
	relay      *relay.Server
	clients    *outbound.Clients
	sessions   *auth.Sessions
	device     auth.Token
	heartbeat  time.Duration
	static     fs.FS
	staticRoot *os.Root
	handler    http.Handler
}

func New(parent context.Context, cfg config.Config, options Options) (*Server, error) {
	ctx, cancel := context.WithCancel(parent)
	envelope, err := hubcrypto.New(cfg.MasterKey)
	if err != nil {
		cancel()
		return nil, err
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "./data"
	}
	repo, err := store.Open(ctx, cfg.DBPath(), envelope)
	if err != nil {
		cancel()
		return nil, err
	}
	clients := outbound.New()
	s := &Server{ctx: ctx, cancel: cancel, repo: repo, clients: clients, sessions: auth.NewSessions(cfg.AdminHash, 0),
		device: auth.NewToken(cfg.DeviceToken), heartbeat: cfg.SSEHeartbeat}
	if s.heartbeat <= 0 {
		s.heartbeat = 25 * time.Second
	}
	if cfg.DeviceTTL <= 0 {
		cfg.DeviceTTL = 75 * time.Second
	}
	s.relay = relay.New(relay.Config{ViewToken: cfg.DeviceToken, IngestToken: cfg.IngestToken,
		DeviceTTL: cfg.DeviceTTL, SSEHeartbeat: s.heartbeat})
	if options.Providers == nil {
		id, err := repo.EnsureSetting(ctx, "kimi_device_id", uuid.NewString())
		if err != nil {
			s.Close()
			return nil, err
		}
		options.Upstream.KimiDeviceID = id
		options.Providers = providers.New(options.Upstream)
	}
	if options.Client == nil {
		options.Client = clients.Client
	}
	s.usage, err = usage.NewCoordinator(ctx, repo, usage.CoordinatorOptions{
		Providers: options.Providers, Client: options.Client, DefaultProxy: cfg.OutboundProxy,
		AutoInterval: cfg.AutoRefresh, PhaseHeartbeat: options.PhaseHeartbeat, Now: options.Now,
	})
	if err != nil {
		s.Close()
		return nil, err
	}
	s.oauth = usage.NewOAuthManager(ctx, repo, s.usage, options.OAuthPollUnit)
	if err := s.loadStatic(cfg.StaticDir); err != nil {
		s.Close()
		return nil, err
	}
	s.handler = s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) Close() {
	s.shutdown.Do(func() {
		s.cancel()
		if s.oauth != nil {
			s.oauth.Close()
		}
		if s.usage != nil {
			s.usage.Close()
		}
		s.clients.Close()
		if s.staticRoot != nil {
			_ = s.staticRoot.Close()
		}
		_ = s.repo.Close()
	})
}

func (s *Server) Serve(listener net.Listener) error {
	httpServer := &http.Server{
		Handler: s.handler, BaseContext: func(net.Listener) context.Context { return s.ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	var expiry sync.WaitGroup
	expiry.Go(func() { s.relay.RunExpiry(s.ctx) })
	stopped := make(chan error, 1)
	go func() {
		<-s.ctx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := httpServer.Shutdown(ctx)
		if err != nil {
			err = errors.Join(err, httpServer.Close())
		}
		stopped <- err
	}()
	err := httpServer.Serve(listener)
	s.cancel()
	expiry.Wait()
	stopErr := <-stopped
	s.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	if err != nil || stopErr != nil {
		return errors.New("HTTP 服务运行或关闭失败")
	}
	return nil
}

func (s *Server) routes() http.Handler {
	admin := s.adminRoutes()
	device := http.NewServeMux()
	device.HandleFunc("GET /api/v1/usage/snapshot", s.getSnapshot)
	device.HandleFunc("POST /api/v1/usage/refresh", s.refresh)
	device.HandleFunc("GET /api/v1/stream/usage", s.stream)
	device.HandleFunc("/", notFound)
	vibe := s.relay.Handler()
	health := http.NewServeMux()
	health.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		send(w, http.StatusOK, map[string]bool{"ok": true})
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		w.Header().Set("X-Content-Type-Options", "nosniff")
		switch {
		case inNamespace(path, "/healthz"):
			health.ServeHTTP(w, r)
		case inNamespace(path, "/api/admin"):
			w.Header().Set("Cache-Control", "no-store")
			if !(path == "/api/admin/login" && r.Method == http.MethodPost) && !s.sessions.Valid(r) {
				sendError(w, http.StatusUnauthorized, "请先登录")
				return
			}
			admin.ServeHTTP(w, r)
		case inNamespace(path, "/api/v1/devices"), inNamespace(path, "/api/v1/stream/devices"):
			vibe.ServeHTTP(w, r)
		case inNamespace(path, "/api/v1"):
			if !s.device.Valid(r) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				sendError(w, http.StatusUnauthorized, "鉴权失败")
				return
			}
			device.ServeHTTP(w, r)
		case inNamespace(path, "/api"):
			notFound(w, r)
		default:
			s.serveStatic(w, r)
		}
	})
}

func inNamespace(path, root string) bool { return path == root || strings.HasPrefix(path, root+"/") }

func notFound(w http.ResponseWriter, _ *http.Request) {
	sendError(w, http.StatusNotFound, "接口不存在")
}

var errBody = errors.New("请求体必须是合法 JSON 对象")

func read(w http.ResponseWriter, r *http.Request, target any, optional bool) error {
	body := http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var value *json.RawMessage
	if err := decoder.Decode(&value); err != nil {
		if optional && errors.Is(err, io.EOF) {
			return nil
		}
		return errBody
	}
	if value == nil || decoder.Decode(new(any)) != io.EOF {
		return errBody
	}
	fields := json.NewDecoder(strings.NewReader(string(*value)))
	fields.DisallowUnknownFields()
	if err := fields.Decode(target); err != nil {
		return errBody
	}
	return nil
}

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func sendError(w http.ResponseWriter, status int, message string) {
	send(w, status, struct {
		Error string `json:"error"`
	}{message})
}

func sendFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errBody), errors.Is(err, errAccount), errors.Is(err, usage.ErrOAuthInput), errors.Is(err, outbound.ErrProxy):
		sendError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		sendError(w, http.StatusNotFound, store.ErrNotFound.Error())
	case errors.Is(err, store.ErrConflict), errors.Is(err, usage.ErrOAuthConflict), errors.Is(err, errWorkspace):
		sendError(w, http.StatusConflict, err.Error())
	case errors.Is(err, usage.ErrUnavailable):
		sendError(w, http.StatusServiceUnavailable, usage.ErrUnavailable.Error())
	case errors.Is(err, usage.ErrOAuthUpstream):
		sendError(w, http.StatusBadGateway, usage.ErrOAuthUpstream.Error())
	default:
		sendError(w, http.StatusInternalServerError, "服务暂时无法完成操作")
	}
}

func (s *Server) rebuild(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.usage.Rebuild(ctx)
}
