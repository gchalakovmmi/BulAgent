package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// RateLimiter is an in-memory bucket limiter for login attempts:
// per-IP and per-username, "5 fails in 15 minutes" style.
type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string][]time.Time
	limit    int
	window   time.Duration
	lockedT  time.Duration
	lastFail map[string]time.Time
}

func NewRateLimiter(limit int, window time.Duration, lockout time.Duration) *RateLimiter {
	return &RateLimiter{
		buckets:  map[string][]time.Time{},
		limit:    limit,
		window:   window,
		lockedT:  lockout,
		lastFail: map[string]time.Time{},
	}
}

// Allow reports whether the key may attempt now.
func (l *RateLimiter) Allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if t, ok := l.lastFail[key]; ok && now.Before(t.Add(l.lockedT)) {
		return false
	}
	// prune
	entries := l.buckets[key]
	kept := entries[:0]
	for _, t := range entries {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	l.buckets[key] = kept
	return len(kept) < l.limit
}

// RecordFail records a failed attempt.
func (l *RateLimiter) RecordFail(key string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buckets[key] = append(l.buckets[key], now)
	if len(l.buckets[key]) >= l.limit {
		l.lastFail[key] = now
		l.buckets[key] = nil
	}
}

// LoginLimiter guards the login endpoint by IP and username.
type LoginLimiter struct {
	perIP       *RateLimiter
	perUsername *RateLimiter
}

func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{
		perIP:       NewRateLimiter(20, 15*time.Minute, 15*time.Minute),
		perUsername: NewRateLimiter(5, 15*time.Minute, 15*time.Minute),
	}
}

func (l *LoginLimiter) allow(ip, username string) bool {
	return l.perIP.Allow(ip) && l.perUsername.Allow("user:"+strings.ToLower(username))
}

func (l *LoginLimiter) fail(ip, username string) {
	l.perIP.RecordFail(ip)
	l.perUsername.RecordFail("user:" + strings.ToLower(username))
}

// Middleware wraps the login handler with rate limiting (checks only;
// failures are recorded by the handler via RecordLoginResult).
func (l *LoginLimiter) Middleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		username := r.FormValue("username")
		if !l.allow(ip, username) {
			w.Header().Set("Retry-After", "900")
			http.Error(w, "too many attempts; try again later", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

// RecordLoginResult records a failed login for lockout bookkeeping.
func RecordLoginResult(l *LoginLimiter, r *http.Request, ok bool) {
	if ok {
		return
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	l.fail(ip, r.FormValue("username"))
}
