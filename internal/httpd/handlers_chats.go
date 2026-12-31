package httpd

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/model"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	chats, err := s.store.ListChats(uc.User.ID, false)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to list chats")
		return
	}
	views.Dashboard(chats, uc.User.Username, "").Render(r.Context(), w)
}

func (s *Server) handleNewChatPage(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	containers, err := s.store.ListContainers(uc.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to list containers")
		return
	}
	views.NewChatForm(containers, "").Render(r.Context(), w)
}

func (s *Server) handleCreateChat(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) {
		return
	}
	uc := auth.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	mode := r.FormValue("container_mode")
	chat := &model.Chat{UserID: uc.User.ID, Title: title}

	if mode == "attach" {
		containerID := r.FormValue("container_id")
		c, err := s.store.GetContainer(uc.User.ID, containerID)
		if err != nil || c == nil {
			views.NewChatForm(s.userContainers(uc), "container not found").Render(r.Context(), w)
			return
		}
		chat.ContainerID = &c.ID
	} else {
		rt, err := s.createRuntimeContainer(uc, title)
		if err != nil {
			views.NewChatForm(s.userContainers(uc), err.Error()).Render(r.Context(), w)
			return
		}
		chat.ContainerID = &rt.ID
	}
	if err := s.store.CreateChat(chat); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to create chat")
		return
	}
	http.Redirect(w, r, "/chats/"+chat.ID, http.StatusSeeOther)
}

func (s *Server) userContainers(uc *auth.UserCtx) []model.Container {
	containers, err := s.store.ListContainers(uc.User.ID)
	if err != nil {
		return nil
	}
	return containers
}

func (s *Server) handleChatPage(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	chat, err := s.loadChat(w, r, uc)
	if err != nil {
		return
	}
	messages, err := s.store.ListMessages(chat.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to load messages")
		return
	}
	chats, _ := s.store.ListChats(uc.User.ID, false)
	var container *model.Container
	if chat.ContainerID != nil {
		container, _ = s.store.GetContainer(uc.User.ID, *chat.ContainerID)
	}
	models := s.modelList()
	views.ChatView(chat, messages, models, container, uc.User.Username, chats).Render(r.Context(), w)
}

// modelList converts the executor model catalog to view models.
func (s *Server) modelList() []model.ModelInfo {
	execModels, err := s.backend.ListModels()
	if err != nil {
		return nil
	}
	out := make([]model.ModelInfo, 0, len(execModels))
	for _, m := range execModels {
		out = append(out, model.ModelInfo{
			Provider:  m.Provider,
			ID:        m.ID,
			Name:      m.Name,
			Reasoning: m.Reasoning,
			PickerID:  m.PickerID,
		})
	}
	return out
}

// loadChat fetches the chat scoped to the user, or writes a 404.
func (s *Server) loadChat(w http.ResponseWriter, r *http.Request, uc *auth.UserCtx) (*model.Chat, error) {
	chat, err := s.store.GetChat(uc.User.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to load chat")
		return nil, err
	}
	if chat == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "chat not found")
		return nil, errors.New("chat not found")
	}
	return chat, nil
}

func (s *Server) handleUpdateChat(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) {
		return
	}
	uc := auth.UserFromContext(r.Context())
	chat, err := s.loadChat(w, r, uc)
	if err != nil {
		return
	}
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	var model_, piSessionID, containerID *string
	if m := r.FormValue("model"); m != "" {
		model_ = &m
	}
	if p := r.FormValue("pi_session_id"); p != "" {
		piSessionID = &p
	}
	if c := r.FormValue("container_id"); c != "" {
		containerID = &c
	}
	var archived *bool
	if a := r.FormValue("archived"); a != "" {
		b := a == "1" || a == "true"
		archived = &b
	}
	if err := s.store.UpdateChat(uc.User.ID, chat.ID, title, model_, piSessionID, containerID, archived); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to update chat")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteChat(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) {
		return
	}
	uc := auth.UserFromContext(r.Context())
	if err := s.store.DeleteChat(uc.User.ID, r.PathValue("id")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, r, http.StatusNotFound, "not_found", "chat not found")
		} else {
			writeError(w, r, http.StatusInternalServerError, "internal", "failed to delete chat")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAPIChats(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	chats, err := s.store.ListChats(uc.User.ID, r.URL.Query().Get("archived") == "1")
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to list chats")
		return
	}
	writeJSON(w, http.StatusOK, chats)
}

func (s *Server) handleAPIChat(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	chat, err := s.loadChat(w, r, uc)
	if err != nil {
		return
	}
	messages, _ := s.store.ListMessages(chat.ID)
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat, "messages": messages})
}
