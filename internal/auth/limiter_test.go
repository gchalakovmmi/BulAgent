package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRateLimiterBucket(t *testing.T) {
	l := NewRateLimiter(3, time.Hour, time.Hour)
	for i := 0; i < 3; i++ {
		if !l.Allow("k") {
			t.Fatalf("attempt %d should be allowed", i)
		}
		l.RecordFail("k")
	}
	if l.Allow("k") {
		t.Fatal("4th attempt must be blocked after 3 fails")
	}
	if !l.Allow("other") {
		t.Fatal("other keys unaffected")
	}
}

func TestRateLimiterLockoutExpires(t *testing.T) {
	l := NewRateLimiter(2, time.Hour, 50*time.Millisecond)
	l.RecordFail("k")
	l.RecordFail("k")
	if l.Allow("k") {
		t.Fatal("must be locked after limit reached")
	}
	time.Sleep(80 * time.Millisecond)
	if !l.Allow("k") {
		t.Fatal("lockout must expire")
	}
}

func TestLoginLimiterPerUsernameCaseInsensitive(t *testing.T) {
	l := NewLoginLimiter()
	for i := 0; i < 5; i++ {
		l.fail("1.2.3.4:5678", "Admin")
	}
	if l.allow("1.2.3.4:5678", "admin") {
		t.Fatal("username bucket must be case-insensitive and locked")
	}
}

func TestLoginLimiterMiddleware429(t *testing.T) {
	l := NewLoginLimiter()
	h := l.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	for i := 0; i < 5; i++ {
		l.fail("5.5.5.5:9999", "victim")
	}
	req := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader("username=victim&password=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "5.5.5.5:9999"
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
}