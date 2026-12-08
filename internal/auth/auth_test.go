package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestToken(t *testing.T) {
	for _, tc := range []struct {
		headers        []string
		device, ingest bool
	}{
		{[]string{"bEaReR device-test"}, true, false},
		{[]string{"Bearer ingest-test"}, false, true},
		{nil, false, false},
		{[]string{"Bearer "}, false, false},
		{[]string{"Bearer device-test", "Bearer device-test"}, false, false},
		{[]string{"Basic device-test"}, false, false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header["Authorization"] = tc.headers
		if NewToken("device-test").Valid(r) != tc.device || NewToken("ingest-test").Valid(r) != tc.ingest || NewToken("").Valid(r) {
			t.Fatal("Bearer 解析或鉴权域错误")
		}
	}
}

func TestSessions(t *testing.T) {
	password := "synthetic-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSessions(hash, time.Hour)
	now := time.Now()
	s.now = func() time.Time { return now }
	r := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	r.RemoteAddr = "192.0.2.10:8080"
	r.Header.Set("X-Forwarded-Proto", "https")
	for range 5 {
		if err := s.Login(httptest.NewRecorder(), r, "wrong"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("错误密码分类不正确 %v", err)
		}
	}
	if err := s.Login(httptest.NewRecorder(), r, password); !errors.Is(err, ErrLimited) {
		t.Fatal("同一个 IP 应被限流")
	}
	r.RemoteAddr = "192.0.2.11:8080"
	w := httptest.NewRecorder()
	if err := s.Login(w, r, password); err != nil {
		t.Fatal(err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("登录缺少 Cookie")
	}
	cookie := cookies[0]
	if cookie.Name != CookieName || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" ||
		cookie.SameSite != http.SameSiteStrictMode || len(cookie.Value) != 43 || cookie.MaxAge != 3600 {
		t.Fatal("Cookie 属性不正确")
	}
	r.AddCookie(cookie)
	if !s.Valid(r) {
		t.Fatal("Session 无效")
	}
	out := httptest.NewRecorder()
	s.Logout(out, r)
	if s.Valid(r) || len(out.Result().Cookies()) != 1 || out.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("登出没有同时销毁 Session 和 Cookie")
	}
	now = now.Add(6 * time.Minute)
	r = httptest.NewRequest(http.MethodPost, "/", nil)
	r.RemoteAddr = "192.0.2.10:8081"
	w = httptest.NewRecorder()
	if err := s.Login(w, r, password); err != nil {
		t.Fatal("失败限流没有过期")
	}
	cookie = w.Result().Cookies()[0]
	if cookie.Secure {
		t.Fatal("HTTP Cookie 不应标记为 Secure")
	}
	r.AddCookie(cookie)
	now = now.Add(time.Hour)
	if s.Valid(r) {
		t.Fatal("过期 Session 仍可用")
	}
}
