package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"home-hub-cloud/internal/usage"
	"home-hub-cloud/internal/usage/quota"
)

func (s *Server) getSnapshot(w http.ResponseWriter, r *http.Request) {
	snapshot := s.usage.Snapshot()
	etag := usage.ETag(snapshot)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", etag)
	for _, header := range r.Header.Values("If-None-Match") {
		for tag := range strings.SplitSeq(header, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" || strings.TrimPrefix(tag, "W/") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	_, _ = w.Write(snapshot.Payload)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	var input usage.RefreshTarget
	if err := read(w, r, &input, true); err != nil {
		sendFailure(w, err)
		return
	}
	if (input.AccountID != "" && !validID(input.AccountID)) ||
		(input.AccountID == "" && input.ProviderID != "" && !validID(input.ProviderID)) {
		sendFailure(w, errAccount)
		return
	}
	id, err := s.usage.StartRefresh(input)
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, http.StatusAccepted, map[string]string{"requestId": id})
}

func validID(s string) bool { return len(s) <= 40 && quota.Identifier.MatchString(s) }

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	initial, events, unsubscribe := s.usage.SubscribeWithRefreshPhase()
	defer unsubscribe()
	defer func() {
		if s.ctx.Err() != nil {
			_ = controller.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		}
	}()
	if frame(w, controller, "usage_snapshot", initial.Payload) != nil {
		return
	}
	idle := time.NewTimer(s.heartbeat)
	defer idle.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			err = frame(w, controller, event.Name, event.Data)
		case <-idle.C:
			err = frame(w, controller, "", nil)
		}
		if err != nil {
			return
		}
		idle.Reset(s.heartbeat)
	}
}

func frame(w http.ResponseWriter, c *http.ResponseController, event string, data []byte) error {
	if err := c.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	defer func() { _ = c.SetWriteDeadline(time.Time{}) }()
	var err error
	if event == "" {
		_, err = io.WriteString(w, ": ping\n\n")
	} else {
		_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	}
	if err != nil {
		return err
	}
	return c.Flush()
}
