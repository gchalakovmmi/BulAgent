package httpd

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
		return
	}
	http.Error(w, message, status)
}

// requirePOST verifies CSRF for state-changing requests.
func (s *Server) requirePOST(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost && r.Method != http.MethodPut &&
		r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		return true
	}
	if auth.CheckCSRF(r) {
		return true
	}
	writeError(w, r, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
	return false
}

func (s *Server) handleSetupPage(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.CountUsers()
	if err != nil || n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	token := issueCSRF(w)
	views.Setup("", "", token).Render(r.Context(), w)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	if username == "" || password == "" {
		token := issueCSRF(w)
		views.Setup(username, "username and password are required", token).Render(r.Context(), w)
		return
	}
	if err := s.auth.Setup(w, username, password); err != nil {
		token := issueCSRF(w)
		views.Setup(username, err.Error(), token).Render(r.Context(), w)
		return
	}
	// A user now exists: the login page is the correct next view. Redirecting
	// to / would bounce an unauthenticated visitor straight back to /login.
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	n, _ := s.store.CountUsers()
	if n == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	token := issueCSRF(w)
	views.Login("", "", token).Render(r.Context(), w)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	u, err := s.auth.Login(w, username, password)
	auth.RecordLoginResult(s.limiter, r, err == nil)
	if err != nil {
		token := issueCSRF(w)
		views.Login(username, "invalid credentials", token).Render(r.Context(), w)
		return
	}
	_ = u
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.Logout(w, r); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "logout failed")
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	if uc == nil {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "login required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":   uc.User.ID,
		"role": uc.User.Role,
		"csrf": uc.CSRF,
	})
}
