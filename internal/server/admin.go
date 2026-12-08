package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"home-hub-cloud/internal/auth"
	"home-hub-cloud/internal/config"
	"home-hub-cloud/internal/outbound"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage"
	"home-hub-cloud/internal/usage/providers"
)

func (s *Server) adminRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/login", s.login)
	mux.HandleFunc("POST /api/admin/logout", s.logout)
	mux.HandleFunc("GET /api/admin/me", adminMe)
	mux.HandleFunc("GET /api/admin/providers", s.adminProviders)
	mux.HandleFunc("GET /api/admin/accounts", s.accounts)
	mux.HandleFunc("POST /api/admin/accounts", s.createAccount)
	mux.HandleFunc("PATCH /api/admin/accounts/{id}", s.patchAccount)
	mux.HandleFunc("DELETE /api/admin/accounts/{id}", s.deleteAccount)
	mux.HandleFunc("POST /api/admin/accounts/reorder", s.reorder)
	mux.HandleFunc("POST /api/admin/oauth/start", s.oauthStart)
	mux.HandleFunc("GET /api/admin/oauth/{flowId}", s.oauthGet)
	mux.HandleFunc("POST /api/admin/oauth/{flowId}/select-org", s.oauthSelect)
	mux.HandleFunc("POST /api/admin/oauth/{flowId}/cancel", s.oauthCancel)
	mux.HandleFunc("POST /api/admin/usage/refresh", s.refresh)
	mux.HandleFunc("POST /api/admin/refresh", s.refresh)
	mux.HandleFunc("GET /api/admin/usage/overview", s.overview)
	mux.HandleFunc("GET /api/admin/stream/usage", s.adminStream(s.stream))
	mux.HandleFunc("GET /api/admin/stream/devices", s.adminStream(s.relay.StreamDevicesWithAgents))
	mux.HandleFunc("GET /api/admin/settings", s.getSettings)
	mux.HandleFunc("PUT /api/admin/settings", s.putSettings)
	mux.HandleFunc("POST /api/admin/proxy/test", s.proxyTest)
	mux.HandleFunc("GET /api/admin/devices", s.adminDevices)
	mux.HandleFunc("/", notFound)
	return mux
}

func (s *Server) adminStream(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			// 已建立的连接也要在会话注销或过期后退出。
			poll := time.NewTicker(min(s.heartbeat, time.Minute))
			defer poll.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-poll.C:
					if !s.sessions.Valid(r) {
						cancel()
						return
					}
				}
			}
		}()
		handler(w, r.WithContext(ctx))
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	err := s.sessions.Login(w, r, input.Password)
	switch {
	case errors.Is(err, auth.ErrLimited):
		w.Header().Set("Retry-After", "300")
		sendError(w, http.StatusTooManyRequests, auth.ErrLimited.Error())
	case err != nil:
		sendError(w, http.StatusUnauthorized, auth.ErrInvalid.Error())
	default:
		adminMe(w, r)
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.sessions.Logout(w, r)
	send(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func adminMe(w http.ResponseWriter, _ *http.Request) {
	send(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) adminProviders(w http.ResponseWriter, _ *http.Request) {
	send(w, http.StatusOK, map[string]any{"providers": providers.Catalog(s.usage.Provider)})
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	records, err := s.repo.Accounts(r.Context())
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, http.StatusOK, struct {
		Snapshot json.RawMessage `json:"snapshot"`
		Accounts []accountView   `json:"accounts"`
	}{s.usage.Snapshot().Payload, accountsView(records)})
}

func (s *Server) adminDevices(w http.ResponseWriter, _ *http.Request) {
	send(w, http.StatusOK, s.relay.DevicesWithAgents())
}

func (s *Server) oauthStart(w http.ResponseWriter, r *http.Request) {
	var input usage.OAuthStart
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	view, err := s.oauth.StartOAuth(r.Context(), input)
	sendOAuth(w, view, err, http.StatusAccepted)
}

func (s *Server) oauthGet(w http.ResponseWriter, r *http.Request) {
	view, err := s.oauth.Get(r.PathValue("flowId"))
	sendOAuth(w, view, err, http.StatusOK)
}

func (s *Server) oauthSelect(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OrgID string `json:"orgId"`
	}
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	view, err := s.oauth.SelectOrg(r.Context(), r.PathValue("flowId"), input.OrgID)
	sendOAuth(w, view, err, http.StatusOK)
}

func (s *Server) oauthCancel(w http.ResponseWriter, r *http.Request) {
	view, err := s.oauth.Cancel(r.PathValue("flowId"))
	sendOAuth(w, view, err, http.StatusOK)
}

func sendOAuth(w http.ResponseWriter, view usage.OAuthView, err error, status int) {
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, status, view)
}

type settingsView struct {
	GlobalProxyURL     string `json:"globalProxyUrl"`
	AutoRefreshEnabled bool   `json:"autoRefreshEnabled"`
	AutoRefreshMinutes int64  `json:"autoRefreshMinutes"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.usage.Settings(r.Context())
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, http.StatusOK, settingsView{outbound.RedactProxy(settings.GlobalProxyURL), settings.AutoRefreshEnabled, settings.AutoRefreshMinutes})
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		GlobalProxyURL     *string `json:"globalProxyUrl"`
		AutoRefreshEnabled *bool   `json:"autoRefreshEnabled"`
		AutoRefreshMinutes *int64  `json:"autoRefreshMinutes"`
	}
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	updates := make(map[string]string)
	if input.GlobalProxyURL != nil {
		selected, err := outbound.Resolve(outbound.Inherit, "", strings.TrimSpace(*input.GlobalProxyURL))
		if err != nil {
			sendFailure(w, err)
			return
		}
		updates[store.GlobalProxy] = selected
	}
	if input.AutoRefreshEnabled != nil {
		updates[store.AutoRefreshEnabled] = strconv.FormatBool(*input.AutoRefreshEnabled)
	}
	if input.AutoRefreshMinutes != nil {
		if *input.AutoRefreshMinutes <= 0 || *input.AutoRefreshMinutes > config.MaxRefreshMinutes {
			sendError(w, http.StatusBadRequest, "自动刷新间隔必须是有效的正整数分钟数")
			return
		}
		updates[store.AutoRefreshMinutes] = strconv.FormatInt(*input.AutoRefreshMinutes, 10)
	}
	if err := s.repo.PutSettings(r.Context(), updates); err != nil {
		sendFailure(w, err)
		return
	}
	s.usage.SettingsChanged()
	s.getSettings(w, r)
}

func (s *Server) proxyTest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ProxyURL  *string `json:"proxyUrl"`
		TargetURL string  `json:"targetUrl"`
	}
	if err := read(w, r, &input, true); err != nil {
		sendFailure(w, err)
		return
	}
	selected := ""
	if input.ProxyURL != nil {
		selected = strings.TrimSpace(*input.ProxyURL)
	} else {
		settings, err := s.usage.Settings(r.Context())
		if err != nil {
			sendFailure(w, err)
			return
		}
		selected = settings.GlobalProxyURL
	}
	if input.TargetURL == "" {
		input.TargetURL = "https://example.com/"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := s.clients.TestProxy(ctx, selected, input.TargetURL)
	status := http.StatusOK
	switch {
	case errors.Is(err, outbound.ErrTarget), errors.Is(err, outbound.ErrProxy):
		status = http.StatusBadRequest
	case err != nil:
		status = http.StatusBadGateway
	}
	send(w, status, result)
}
