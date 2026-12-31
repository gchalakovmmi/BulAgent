package httpd

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

// currentUser resolves the authenticated user for a request (used by SSE).
func (s *Server) currentUser(r *http.Request) (*auth.UserCtx, error) {
	uc := auth.UserFromContext(r.Context())
	if uc != nil {
		return uc, nil
	}
	u, sess, err := s.auth.User(r)
	if err != nil || u == nil {
		return nil, err
	}
	token, _ := auth.NewCSRFToken()
	return auth.UserCtxFrom(u, sess.ID, token), nil
}

// settings persistence (single row, id = 1).

func (s *Server) settingsGet(defaultModel string, idleMin int) (string, int) {
	var dm string
	var im int
	err := s.db.QueryRow("SELECT default_model, idle_minutes FROM settings WHERE id = 1").Scan(&dm, &im)
	if err == sql.ErrNoRows {
		return defaultModel, idleMin
	}
	if err != nil {
		return defaultModel, idleMin
	}
	return dm, im
}

func (s *Server) dbSet(defaultModel string, idleMin int) error {
	_, err := s.db.Exec(
		"INSERT INTO settings (id, default_model, idle_minutes) VALUES (1, ?, ?) "+
			"ON CONFLICT(id) DO UPDATE SET default_model = excluded.default_model, idle_minutes = excluded.idle_minutes",
		defaultModel, idleMin)
	return err
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	dm, im := s.settingsGet("", s.idleMin)
	models := s.modelList()
	views.SettingsPage(dm, im, s.cfg.SharedDir, s.backend.Name(), uc.User.Username, models, "").Render(r.Context(), w)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) && r.Method != http.MethodPut {
		return
	}
	uc := auth.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	dm := r.FormValue("default_model")
	im := s.idleMin
	if v := r.FormValue("idle_timeout_minutes"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			im = n
		}
	}
	if err := s.dbSet(dm, im); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to save settings")
		return
	}
	models := s.modelList()
	views.SettingsPage(dm, im, s.cfg.SharedDir, s.backend.Name(), uc.User.Username, models, "").Render(r.Context(), w)
}

func (s *Server) handleAPISettings(w http.ResponseWriter, r *http.Request) {
	dm, im := s.settingsGet("", s.idleMin)
	if r.Method == http.MethodPut {
		var body struct {
			DefaultModel string `json:"default_model"`
			IdleMinutes  int    `json:"idle_timeout_minutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, r, http.StatusBadRequest, "bad_request", "malformed JSON")
			return
		}
		if body.IdleMinutes <= 0 {
			body.IdleMinutes = im
		}
		if err := s.dbSet(body.DefaultModel, body.IdleMinutes); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal", "failed to save settings")
			return
		}
		dm, im = body.DefaultModel, body.IdleMinutes
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default_model":        dm,
		"idle_timeout_minutes": im,
		"shared_dir":           s.cfg.SharedDir,
		"backend":              s.backend.Name(),
	})
}
