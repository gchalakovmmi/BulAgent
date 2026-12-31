package httpd

import (
	"net/http"
	"sync"
	"time"
)

// hub fans agent events out to SSE subscribers of one chat (§11.4).
type hub struct {
	mu   sync.Mutex
	subs map[*sseWriter]bool
}

var (
	hubsMu sync.Mutex
	hubs   = map[string]*hub{}
)

func getHub(chatID string) *hub {
	hubsMu.Lock()
	defer hubsMu.Unlock()
	h, ok := hubs[chatID]
	if !ok {
		h = &hub{subs: map[*sseWriter]bool{}}
		hubs[chatID] = h
	}
	return h
}

func dropHub(chatID string) {
	hubsMu.Lock()
	defer hubsMu.Unlock()
	delete(hubs, chatID)
}

func emitEvent(chatID, name, html string) {
	h := getHub(chatID)
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		sub.Event(name, html)
	}
}

// handleChatStream is the SSE endpoint for a chat page (§11.4).
func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	uc, err := s.currentUser(r)
	if err != nil || uc == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	chat, err := s.loadChat(w, r, uc)
	if err != nil {
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		// ResponseWriter does not support flushing: respond successfully
		// without streaming (curl/test harness).
		w.WriteHeader(http.StatusOK)
		return
	}
	sw, ok := newSSEWriter(w)
	if !ok {
		return
	}
	h := getHub(chat.ID)

	ctx := r.Context()
	h.mu.Lock()
	h.subs[sw] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, sw)
		h.mu.Unlock()
	}()

	// Keep-alive ping until the client disconnects.
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sw.Ping()
		}
	}
}
