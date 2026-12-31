package httpd

import (
	"net/http"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
)

// issueCSRF generates a CSRF token for unauthenticated pages (setup/login),
// setting it as a non-HttpOnly cookie readable by JS, and returns it.
func issueCSRF(w http.ResponseWriter) string {
	token, err := auth.NewCSRFToken()
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "bulagent_csrf",
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
	return token
}
