package httpd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/config"
	"github.com/gchalakovmmi/BulAgent/internal/db"
	"github.com/gchalakovmmi/BulAgent/internal/db/repos"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	cfg, err := config.Load() // uses env/defaults; DATA_DIR may be set by caller
	if err != nil {
		t.Skipf("config load: %v", err)
	}
	cfg.SecureCookies = false // httptest serves plain HTTP
	d, err := db.OpenTemp()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	store := repos.New(d)
	srv := NewServer(Options{
		Cfg:       cfg,
		DB:        d,
		Store:     store,
		Backend:   executor.NewMockBackend(),
		IdleMin:   30,
		StaticDir: t.TempDir(),
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	// Do not auto-follow redirects: tests assert 303s and Location headers.
	ts.Client().CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return srv, ts
}

// client is an httptest.Client that auto-carries cookies and CSRF header.
type client struct {
	c      *http.Client
	csrf   string
	cookies map[string]string
}

func (c *client) do(t *testing.T, method, url string, body string, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Requested-With", "true")
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	for _, ck := range resp.Cookies() {
		c.cookies[ck.Name] = ck.Value
		if ck.Name == "bulagent_csrf" {
			c.csrf = ck.Value
		}
	}
	return resp
}

func TestSetupLoginFlow(t *testing.T) {
	auth.SetSecureCookies(false)
	t.Cleanup(func() { auth.SetSecureCookies(true) })
	_, ts := newTestServer(t)
	c := &client{c: ts.Client(), cookies: map[string]string{}}

	// /setup renders without users.
	resp := c.do(t, http.MethodGet, ts.URL+"/setup", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Setup requires CSRF? Setup is pre-auth; it issues a fresh CSRF cookie.
	form := "username=admin&password=supersecret123"
	// Setup redirects to /login (a user now exists; / would bounce to /login).
	resp = c.do(t, http.MethodPost, ts.URL+"/setup", form, "application/x-www-form-urlencoded")
	if resp.StatusCode != http.StatusSeeOther {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		resp.Body.Close()
		t.Fatalf("POST /setup: %d (want 303) body=%s", resp.StatusCode, b)
	}
	resp.Body.Close()
	resp = c.do(t, http.MethodPost, ts.URL+"/login", "username=admin&password=supersecret123", "application/x-www-form-urlencoded")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /login: %d (want 303)", resp.StatusCode)
	}
	// Login must set the JS-readable CSRF cookie (double-submit pattern).
	var loginCSRF string
	for _, ck := range resp.Cookies() {
		if ck.Name == "bulagent_csrf" {
			loginCSRF = ck.Value
		}
	}
	resp.Body.Close()
	if loginCSRF == "" {
		t.Fatal("login did not set bulagent_csrf cookie")
	}

	// Session cookie established; /api/auth/me works.
	resp = c.do(t, http.MethodGet, ts.URL+"/api/auth/me", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me: %d", resp.StatusCode)
	}
	var me struct {
		ID   string `json:"id"`
		Role string `json:"role"`
		CSRF string `json:"csrf"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	resp.Body.Close()
	if me.Role != "admin" || me.CSRF == "" {
		t.Fatalf("unexpected me: %+v", me)
	}
	c.csrf = me.CSRF

	// Second setup redirects to login.
	resp = c.do(t, http.MethodGet, ts.URL+"/setup", "", "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /setup with users: %d (want 303)", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestUnauthenticatedRejected(t *testing.T) {
	auth.SetSecureCookies(false)
	t.Cleanup(func() { auth.SetSecureCookies(true) })
	_, ts := newTestServer(t)
	c := &client{c: ts.Client(), cookies: map[string]string{}}

	// Fresh server without users: / redirects to /setup.
	resp := c.do(t, http.MethodGet, ts.URL+"/", "", "")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET / unauth: %d (want 303)", resp.StatusCode)
	}
	resp.Body.Close()

	// After setup, logged out client is rejected on API.
	form := "username=admin&password=supersecret123"
	resp = c.do(t, http.MethodPost, ts.URL+"/setup", form, "application/x-www-form-urlencoded")
	resp.Body.Close()

	loggedOut := &client{c: ts.Client(), cookies: map[string]string{}}
	resp = loggedOut.do(t, http.MethodGet, ts.URL+"/api/chats", "", "")
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("api/chats unauth: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestCSRFRequired(t *testing.T) {
	auth.SetSecureCookies(false)
	t.Cleanup(func() { auth.SetSecureCookies(true) })
	_, ts := newTestServer(t)
	c := &client{c: ts.Client(), cookies: map[string]string{}}
	form := "username=admin&password=supersecret123"
	resp := c.do(t, http.MethodPost, ts.URL+"/setup", form, "application/x-www-form-urlencoded")
	resp.Body.Close()

	// POST /chats with NO CSRF signal (no htmx header, no token, no csrf
	// cookie) must be rejected. Use a bare client with no cookie jar.
	bare := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/chats", strings.NewReader("title=x"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Carry the session cookie but NO csrf cookie/header/htmx signal.
	for k, v := range c.cookies {
		if k != "bulagent_csrf" {
			req.AddCookie(&http.Cookie{Name: k, Value: v})
		}
	}
	resp, err = bare.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /chats without CSRF: %d (want 403)", resp.StatusCode)
	}
	resp.Body.Close()

	// With htmx header it passes.
	resp = c.do(t, http.MethodPost, ts.URL+"/chats", "title=x", "application/x-www-form-urlencoded")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /chats with CSRF: %d (want 303)", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestChatMessageTurnEndToEnd(t *testing.T) {
	auth.SetSecureCookies(false)
	t.Cleanup(func() { auth.SetSecureCookies(true) })
	_, ts := newTestServer(t)
	c := &client{c: ts.Client(), cookies: map[string]string{}}
	form := "username=admin&password=supersecret123"
	resp := c.do(t, http.MethodPost, ts.URL+"/setup", form, "application/x-www-form-urlencoded")
	resp.Body.Close()

	// Create a chat (new container).
	resp = c.do(t, http.MethodPost, ts.URL+"/chats", "title=Test chat", "application/x-www-form-urlencoded")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create chat: %d", resp.StatusCode)
	}
	chatURL := resp.Header.Get("Location")
	resp.Body.Close()

	// Send a message.
	resp = c.do(t, http.MethodPost, ts.URL+chatURL+"/messages", "message=hello agent", "application/x-www-form-urlencoded")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("send message: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Wait for the mock turn to persist the assistant reply.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp = c.do(t, http.MethodGet, ts.URL+"/api/chats", "", "")
		var chats []struct {
			ID string `json:"ID"`
		}
		json.NewDecoder(resp.Body).Decode(&chats)
		resp.Body.Close()
		if len(chats) > 0 {
			resp = c.do(t, http.MethodGet, ts.URL+"/api/chats/"+chats[0].ID, "", "")
			var payload struct {
				Messages []struct {
					Role    string `json:"Role"`
					Content string `json:"Content"`
				} `json:"messages"`
			}
			json.NewDecoder(resp.Body).Decode(&payload)
			resp.Body.Close()
			for _, m := range payload.Messages {
				if m.Role == "assistant" && strings.Contains(m.Content, "mock agent") {
					return // turn persisted
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("assistant reply not persisted within deadline")
}

func TestSecurityHeaders(t *testing.T) {
	_, ts := newTestServer(t)
	resp, err := http.Get(ts.URL + "/login")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	for _, h := range []string{
		"Content-Security-Policy",
		"X-Content-Type-Options",
		"Referrer-Policy",
		"X-Frame-Options",
	} {
		if resp.Header.Get(h) == "" {
			t.Fatalf("missing header %s", h)
		}
	}
}