package httpd

import (
	"net/http"

	"github.com/gchalakovmmi/BulAgent/internal/model"
)

// handleAPIModels returns the pi model catalog (best-effort; empty when the
// backend cannot reach pi). Model picker ids are provider/id (§8) — never keys.
func (s *Server) handleAPIModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.backend.ListModels()
	if err != nil {
		writeJSON(w, http.StatusOK, []model.ModelInfo{})
		return
	}
	out := make([]model.ModelInfo, 0, len(models))
	for _, m := range models {
		out = append(out, model.ModelInfo{
			Provider:  m.Provider,
			ID:        m.ID,
			Name:      m.Name,
			Reasoning: m.Reasoning,
			PickerID:  m.PickerID,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
