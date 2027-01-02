package httpd

import (
	"log"
	"net/http"
	"sync"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

// termLocks serializes browser terminal sessions per container: one shell at
// a time, so two tabs cannot fight over the same TTY (and pi RPC execs stay
// predictable).
var termLocks sync.Map // container id -> *sync.Mutex

func containerLock(id string) *sync.Mutex {
	v, _ := termLocks.LoadOrStore(id, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// handleContainerTerminalPage renders the terminal page (xterm host div +
// loader script) for a running container owned by the current user.
func (s *Server) handleContainerTerminalPage(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	c, err := s.store.GetContainer(uc.User.ID, r.PathValue("id"))
	if err != nil || c == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "container not found")
		return
	}
	if c.Status != "running" {
		http.Redirect(w, r, "/containers", http.StatusSeeOther)
		return
	}
	views.TerminalPage(c.ID, c.Name).Render(r.Context(), w)
}

// handleContainerTerminal upgrades to a WebSocket and attaches an interactive
// shell inside the container (docker exec -it / host shell for local backend).
// Security: session auth (Guard), same-origin check (upgrader), ownership of
// the container row (DB), and no shell args from the client — the command is
// fixed server-side.
func (s *Server) handleContainerTerminal(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	c, err := s.store.GetContainer(uc.User.ID, r.PathValue("id"))
	if err != nil || c == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "container not found")
		return
	}
	rt, err := s.toRuntimeContainer(c)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "invalid container")
		return
	}
	if rt.Status != "running" {
		writeError(w, r, http.StatusConflict, "not_running", "container is not running — start it first")
		return
	}

	ws, err := upgrader(r, w)
	if err != nil {
		log.Printf("terminal upgrade rejected (%s): %v", c.Name, err)
		writeError(w, r, http.StatusForbidden, "ws_upgrade", "websocket upgrade failed")
		return
	}

	lock := containerLock(c.ID)
	lock.Lock()
	defer lock.Unlock()

	stdout, stdin, err := s.backend.ExecInteractive(rt, []string{"/bin/sh"})
	if err != nil {
		_ = ws.Close()
		writeError(w, r, http.StatusInternalServerError, "exec", "failed to start shell: "+err.Error())
		return
	}

	sess := &wsSession{ws: ws, in: stdout, out: stdin}
	go sess.pump()
	for {
		msg, err := ws.ReadMessage()
		if err != nil {
			break
		}
		if _, werr := stdin.Write(msg); werr != nil {
			break
		}
	}
	sess.Close()
}