package httpd

import (
	"fmt"
	"net/http"
)

// sseWriter wraps a ResponseWriter emitting Server-Sent Events (§11.4).
type sseWriter struct {
	w http.ResponseWriter
}

func newSSEWriter(w http.ResponseWriter) (*sseWriter, bool) {
	if _, ok := w.(http.Flusher); !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Disable proxy buffering (nginx X-Accel-Buffering) — §15.1.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	return &sseWriter{w: w}, true
}

// Event writes one named event with an HTML fragment payload.
func (s *sseWriter) Event(name, html string) {
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, html)
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Ping keeps the connection alive through proxies.
func (s *sseWriter) Ping() {
	fmt.Fprintf(s.w, ": ping\n\n")
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}
