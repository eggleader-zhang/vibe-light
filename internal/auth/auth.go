package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const CookieName = "hub_admin_session"

var (
	ErrInvalid = errors.New("登录失败")
	ErrLimited = errors.New("登录尝试过多，请稍后重试")
)

type Token struct {
	digest [sha256.Size]byte
	set    bool
}

func NewToken(value string) Token {
	return Token{digest: sha256.Sum256([]byte(value)), set: value != ""}
}

func (t Token) Valid(r *http.Request) bool {
	headers := r.Header.Values("Authorization")
	if !t.set || len(headers) != 1 {
		return false
	}
	scheme, value, found := strings.Cut(headers[0], " ")
	value = strings.TrimSpace(value)
	if !found || !strings.EqualFold(scheme, "Bearer") || value == "" {
		return false
	}
	got := sha256.Sum256([]byte(value))
	return subtle.ConstantTimeCompare(got[:], t.digest[:]) == 1
}

type failureWindow struct {
	attempts int
	until    time.Time
}

type Sessions struct {
	mu         sync.Mutex
	hash       []byte
	sessions   map[[sha256.Size]byte]time.Time
	failures   map[string]failureWindow
	ttl        time.Duration
	now        func() time.Time
	bcryptGate chan struct{}
}

func NewSessions(hash []byte, ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &Sessions{
		hash: append([]byte(nil), hash...), ttl: ttl, now: time.Now,
		sessions: make(map[[sha256.Size]byte]time.Time), failures: make(map[string]failureWindow),
		bcryptGate: make(chan struct{}, 4),
	}
}

func (s *Sessions) Login(w http.ResponseWriter, r *http.Request, password string) error {
	ip := remoteIP(r)
	if !s.reserve(ip, s.now()) {
		return ErrLimited
	}
	select {
	case s.bcryptGate <- struct{}{}:
		defer func() { <-s.bcryptGate }()
	case <-r.Context().Done():
		return ErrInvalid
	default:
		return ErrLimited
	}
	if len(password) > 72 || len(s.hash) == 0 || bcrypt.CompareHashAndPassword(s.hash, []byte(password)) != nil {
		return ErrInvalid
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ErrInvalid
	}
	id := base64.RawURLEncoding.EncodeToString(random[:])
	expiry := s.now().Add(s.ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, err := r.Cookie(CookieName); err == nil {
		delete(s.sessions, sha256.Sum256([]byte(old.Value)))
	}
	if len(s.sessions) >= 256 {
		for key, until := range s.sessions {
			if !until.After(s.now()) {
				delete(s.sessions, key)
			}
		}
		if len(s.sessions) >= 256 {
			return ErrLimited
		}
	}
	delete(s.failures, ip)
	s.sessions[sha256.Sum256([]byte(id))] = expiry
	http.SetCookie(w, sessionCookie(r, id, expiry, max(1, int(s.ttl.Seconds()))))
	return nil
}

func (s *Sessions) Valid(r *http.Request) bool {
	cookie, err := r.Cookie(CookieName)
	if err != nil || len(cookie.Value) != 43 {
		return false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sessions[key].After(s.now()) {
		delete(s.sessions, key)
		return false
	}
	return true
}

func (s *Sessions) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(CookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, sha256.Sum256([]byte(cookie.Value)))
		s.mu.Unlock()
	}
	http.SetCookie(w, sessionCookie(r, "", time.Unix(1, 0), -1))
}

func (s *Sessions) reserve(ip string, now time.Time) bool {
	const maxIPs = 4096
	s.mu.Lock()
	defer s.mu.Unlock()
	window := s.failures[ip]
	if !window.until.After(now) {
		if len(s.failures) >= maxIPs {
			for key, entry := range s.failures {
				if !entry.until.After(now) {
					delete(s.failures, key)
				}
			}
			if len(s.failures) >= maxIPs {
				return false
			}
		}
		window = failureWindow{until: now.Add(5 * time.Minute)}
	}
	if window.attempts >= 5 {
		return false
	}
	window.attempts++
	s.failures[ip] = window
	return true
}

func remoteIP(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if parsed := net.ParseIP(ip); parsed != nil {
		return parsed.String()
	}
	return "unknown"
}

func sessionCookie(r *http.Request, value string, expiry time.Time, age int) *http.Cookie {
	secure := r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	return &http.Cookie{
		Name: CookieName, Value: value, Path: "/", MaxAge: age, Expires: expiry,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	}
}
