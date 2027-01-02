package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/db/repos"
	"github.com/gchalakovmmi/BulAgent/internal/model"
)

const (
	CookieName    = "bulagent_session"
	CSRFHeader    = "X-CSRF-Token"
	htmxHeaderVal = "true"
)

type ctxKey string

const (
	ctxUserKey  ctxKey = "user"
	ctxSessKey  ctxKey = "session"
	ctxCSRFDisc ctxKey = "csrf-disclosure"
)

// Service ties auth operations to the DB store.
type Service struct {
	Store *repos.Store
	TTL   time.Duration
}

func NewService(store *repos.Store, ttl time.Duration) *Service {
	if ttl == 0 {
		ttl = 30 * 24 * time.Hour
	}
	return &Service{Store: store, TTL: ttl}
}

type UserCtx struct {
	User   *model.User
	SessID string
	CSRF   string
}

func UserFromContext(ctx context.Context) *UserCtx {
	u, _ := ctx.Value(ctxUserKey).(*UserCtx)
	return u
}

// UserCtxFrom builds a UserCtx (used when resolving sessions outside Guard).
func UserCtxFrom(u *model.User, sessID, csrf string) *UserCtx {
	return &UserCtx{User: u, SessID: sessID, CSRF: csrf}
}

// Setup creates the first admin user and a session.
func (s *Service) Setup(w http.ResponseWriter, username, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	u, err := s.Store.CreateUser(username, hash, "admin")
	if err != nil {
		return err
	}
	sess, err := s.Store.CreateSession(u.ID, s.TTL)
	if err != nil {
		return err
	}
	s.setSessionCookie(w, sess)
	setCSRFCookie(w, sess.CSRFToken)
	return nil
}

// Login authenticates and creates a session. Returns ErrLockedOut on rate limit.
func (s *Service) Login(w http.ResponseWriter, username, password string) (*model.User, error) {
	u, err := s.Store.UserByUsername(username)
	if err != nil {
		return nil, err
	}
	if u == nil || !VerifyPassword(password, u.PasswordHash) {
		return nil, errors.New("invalid credentials")
	}
	sess, err := s.Store.CreateSession(u.ID, s.TTL)
	if err != nil {
		return nil, err
	}
	s.setSessionCookie(w, sess)
	setCSRFCookie(w, sess.CSRFToken)
	return u, nil
}

func (s *Service) setSessionCookie(w http.ResponseWriter, sess *model.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   secureCookieDefault,
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.ExpiresAt,
	})
}

// setCSRFCookie writes the session CSRF token as a JS-readable cookie.
func setCSRFCookie(w http.ResponseWriter, token string) {
	if token == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "bulagent_csrf",
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

// secureCookieDefault is toggled by middleware via SetSecureCookies.
var secureCookieDefault = true

func SetSecureCookies(v bool) { secureCookieDefault = v }

// Logout revokes the current session.
func (s *Service) Logout(w http.ResponseWriter, r *http.Request) error {
	uc := UserFromContext(r.Context())
	if uc != nil && uc.SessID != "" {
		if err := s.Store.RevokeSession(uc.SessID); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: "bulagent_csrf", Value: "", Path: "/", MaxAge: -1})
	return nil
}

// User resolves the session from the request cookie.
func (s *Service) User(r *http.Request) (*model.User, *model.Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil, nil, nil
	}
	sess, err := s.Store.SessionByID(c.Value)
	if err != nil {
		return nil, nil, err
	}
	if sess == nil {
		return nil, nil, nil
	}
	u, err := s.Store.UserByID(sess.UserID)
	if err != nil {
		return nil, nil, err
	}
	if u == nil {
		return nil, nil, nil
	}
	// Sliding expiry.
	if err := s.Store.TouchSession(sess.ID, time.Now().Add(s.TTL)); err != nil {
		return nil, nil, err
	}
	return u, sess, nil
}

// NewCSRFToken returns a random per-session token.
func NewCSRFToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// WithUser returns a request context carrying user + CSRF token.
func WithUser(r *http.Request, u *model.User, sessID, csrf string) *http.Request {
	ctx := context.WithValue(r.Context(), ctxUserKey, &UserCtx{User: u, SessID: sessID, CSRF: csrf})
	return r.WithContext(ctx)
}

// RequireUser guards a route; returns an error to render/return.
var ErrUnauthorized = errors.New("unauthorized")

func (s *Service) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, sess, err := s.User(r)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if u == nil {
			if wantsJSON(r) {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized", "login required")
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		next.ServeHTTP(w, WithUser(r, u, sess.ID, sess.CSRFToken))
	})
}

// CheckCSRF verifies state-changing requests: htmx header or CSRF token param.
func CheckCSRF(r *http.Request) bool {
	if r.Header.Get("X-Requested-With") == htmxHeaderVal {
		return true
	}
	if r.Header.Get("HX-Request") == "true" {
		return true
	}
	token := r.FormValue("csrf_token")
	if token == "" {
		token = r.Header.Get(CSRFHeader)
	}
	if token == "" {
		if c, err := r.Cookie("bulagent_csrf"); err == nil {
			token = c.Value
		}
	}
	uc := UserFromContext(r.Context())
	if token == "" || uc == nil || uc.CSRF == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(uc.CSRF)) == 1
}

func wantsJSON(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Accept"), "application/json") ||
		strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":{"code":%q,"message":%q}}`, code, message)
}
