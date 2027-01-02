package httpd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
	"github.com/gchalakovmmi/BulAgent/internal/model"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

// turn is a live agent turn for one chat.
type turn struct {
	sess   executor.AgentSession
	cancel context.CancelFunc
	sessID *string
	done   chan struct{}
	finish sync.Once
}

func (t *turn) complete() { t.finish.Do(func() { close(t.done) }) }

// server-side turn registry keyed by chat id (DB owns persistence; this owns liveness).
var turnRegistry sync.Map // chatID -> *turn

func (s *Server) registerTurn(chatID string, cancel context.CancelFunc, done chan struct{}) *turn {
	t := &turn{cancel: cancel, done: done}
	if old, ok := turnRegistry.LoadAndDelete(chatID); ok {
		oldT := old.(*turn)
		oldT.cancel()
		oldT.complete()
	}
	turnRegistry.Store(chatID, t)
	return t
}

func (s *Server) activeTurn(chatID string) *turn {
	v, ok := turnRegistry.Load(chatID)
	if !ok {
		return nil
	}
	return v.(*turn)
}

func (s *Server) clearTurn(chatID string) { turnRegistry.Delete(chatID) }

// handleSendMessage persists the user message and starts the pi turn.
// The reply streams to the chat page via SSE (§11.4).
func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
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
	prompt := strings.TrimSpace(r.FormValue("message"))
	if prompt == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "empty message")
		return
	}
	if chat.ContainerID == nil {
		writeError(w, r, http.StatusConflict, "no_container", "chat has no container — attach one first")
		return
	}

	// Persist the user message; auto-title from the first message (§6).
	userMsg := &model.Message{
		ChatID:  chat.ID,
		Role:    "user",
		Content: mustJSON(model.MessagePayload{Text: prompt}),
	}
	if err := s.store.AddMessage(userMsg); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to persist message")
		return
	}
	if chat.Title == "" || chat.Title == "New chat" {
		title := prompt
		if len(title) > 50 {
			title = title[:50]
		}
		s.store.UpdateChat(uc.User.ID, chat.ID, title, nil, nil, nil, nil)
	}

	container, err := s.store.GetContainer(uc.User.ID, *chat.ContainerID)
	if err != nil || container == nil {
		writeError(w, r, http.StatusConflict, "no_container", "bound container missing")
		return
	}
	s.store.TouchContainer(uc.User.ID, container.ID)

	s.startTurn(uc, chat, container, prompt)
	// htmx swapped the response into #composer-result; render nothing so the
	// raw JSON never reaches the page. The reply streams via SSE instead.
	w.WriteHeader(http.StatusAccepted)
}

// startTurn opens an agent session and streams events onto the SSE channel.
func (s *Server) startTurn(uc *auth.UserCtx, chat *model.Chat, container *model.Container, prompt string) {
	_, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t := s.registerTurn(chat.ID, cancel, done)

	rt, err := s.toRuntimeContainer(container)
	if err != nil {
		emitError(chat.ID, err.Error())
		cancel()
		t.complete()
		return
	}
	opts := executor.AgentTurnOptions{
		ChatID:      chat.ID,
		PiSessionID: deref(chat.PiSessionID),
		Model:       deref(chat.Model),
		Cwd:         "/workspace",
	}
	sess, err := s.backend.OpenAgentSession(rt, opts)
	if err != nil {
		emitError(chat.ID, fmt.Sprintf("agent session: %v", err))
		cancel()
		t.complete()
		return
	}
	t.sess = sess
	if sid := sess.SessionID(); sid != "" && sid != deref(chat.PiSessionID) {
		t.sessID = &sid
		s.store.UpdateChat(uc.User.ID, chat.ID, "", nil, &sid, nil, nil)
	}

	events, err := sess.Send(prompt, false)
	if err != nil {
		emitError(chat.ID, fmt.Sprintf("send: %v", err))
		sess.Close()
		cancel()
		t.complete()
		return
	}

	go s.streamTurn(chat, sess, events, cancel, t)
}

// streamTurn pumps AgentEvents into the per-chat SSE hub and persists the
// assistant message when the turn ends.
func (s *Server) streamTurn(chat *model.Chat, sess executor.AgentSession, events <-chan executor.AgentEvent, cancel context.CancelFunc, t *turn) {
	defer func() {
		sess.Close()
		cancel()
		t.complete()
	}()

	var builder strings.Builder
	toolCards := strings.Builder{}
	gotError := false

	for ev := range events {
		switch ev.Type {
		case "text-delta", "thinking":
			builder.WriteString(ev.Text)
			emitEvent(chat.ID, "assistant-delta", renderHTML(views.AssistantSlot(builder.String())))
		case "tool-call", "tool-result":
			toolCards.WriteString(renderToolCard(ev))
			emitEvent(chat.ID, "tool-card", toolCards.String())
		case "error":
			gotError = true
			emitEvent(chat.ID, "error-card", renderHTML(views.ErrorCard(ev.Text)))
		case "session":
			if ev.Text != "" && ev.Text != deref(chat.PiSessionID) {
				s.store.UpdateChat(chat.UserID, chat.ID, "", nil, &ev.Text, nil, nil)
			}
		case "usage":
			// informational only; not rendered in the MVP chat.
		}
	}

	// Persist the assistant message (DB is the source of truth, §5).
	text := strings.TrimSpace(builder.String())
	if text != "" || gotError {
		assistantMsg := &model.Message{
			ChatID:  chat.ID,
			Role:    "assistant",
			Content: mustJSON(model.MessagePayload{Text: text}),
		}
		if err := s.store.AddMessage(assistantMsg); err != nil {
			emitError(chat.ID, "failed to persist assistant message")
		}
	}
	s.store.UpdateChat(chat.UserID, chat.ID, "", nil, nil, nil, nil) // bump updated_at
	emitEvent(chat.ID, "turn-done", renderHTML(views.TurnDone()))
}

func renderToolCard(ev executor.AgentEvent) string {
	var sb strings.Builder
	if err := views.ToolCard(ev).Render(context.Background(), &sb); err != nil {
		return ""
	}
	return sb.String()
}

func emitError(chatID, msg string) {
	emitEvent(chatID, "error-card", renderHTML(views.ErrorCard(msg)))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func mustJSON(v model.MessagePayload) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"text":""}`
	}
	return string(b)
}

// handleAbort cancels the current turn for a chat.
func (s *Server) handleAbort(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) {
		return
	}
	uc := auth.UserFromContext(r.Context())
	chat, err := s.loadChat(w, r, uc)
	if err != nil {
		return
	}
	t := s.activeTurn(chat.ID)
	if t == nil {
		writeError(w, r, http.StatusConflict, "no_turn", "no active turn")
		return
	}
	t.cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSteer sends a mid-run steer message (§11.2, optional).
func (s *Server) handleSteer(w http.ResponseWriter, r *http.Request) {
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
	text := strings.TrimSpace(r.FormValue("message"))
	if text == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "empty steer")
		return
	}
	t := s.activeTurn(chat.ID)
	if t == nil || t.sess == nil {
		writeError(w, r, http.StatusConflict, "no_turn", "no active turn to steer")
		return
	}
	events, err := t.sess.Send(text, true)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "steer failed")
		return
	}
	go func() {
		for ev := range events {
			switch ev.Type {
			case "text-delta", "thinking":
				emitEvent(chat.ID, "assistant-delta", renderHTML(views.AssistantSlot(ev.Text)))
			case "tool-call", "tool-result":
				emitEvent(chat.ID, "tool-card", renderToolCard(ev))
			case "error":
				emitEvent(chat.ID, "error-card", renderHTML(views.ErrorCard(ev.Text)))
			}
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
