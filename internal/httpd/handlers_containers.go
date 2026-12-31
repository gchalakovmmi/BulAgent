package httpd

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
	"github.com/gchalakovmmi/BulAgent/internal/model"
	"github.com/gchalakovmmi/BulAgent/internal/views"
)

// toRuntimeContainer maps a DB container row to the executor handle.
func (s *Server) toRuntimeContainer(c *model.Container) (executor.Container, error) {
	return executor.Container{
		ID:         c.ID,
		Name:       c.Name,
		Backend:    c.Backend,
		BackendRef: c.BackendRef,
		Status:     c.Status,
		Workdir:    c.Workdir,
	}, nil
}

// createRuntimeContainer creates a container through the executor backend and
// persists its DB row. Shared volumes (§10) and the workdir (§9.3) are attached.
func (s *Server) createRuntimeContainer(uc *auth.UserCtx, title string) (*model.Container, error) {
	name := "bulagent-" + time.Now().Format("20060102-150405")
	workdir := filepath.Join(s.cfg.DataDir, "workspaces", name)

	rt, err := s.backend.CreateContainer(executor.ContainerSpec{
		Name:    name,
		Workdir: workdir,
		SharedVolumes: []executor.SharedVolumeMount{
			{HostPath: s.cfg.SharedPaths()["pi"], ContainerPath: "/home/agent/.pi"},
			{HostPath: s.cfg.SharedPaths()["agents"], ContainerPath: "/home/agent/.agents"},
			{HostPath: s.cfg.SharedPaths()["cache"], ContainerPath: "/home/agent/.cache"},
			{HostPath: s.cfg.SharedPaths()["gitconfig"], ContainerPath: "/home/agent/.gitconfig", ReadOnly: true},
		},
		Env: map[string]string{
			"PI_CODING_AGENT_DIR":         filepath.Join(s.cfg.SharedDir, "pi"),
			"PI_CODING_AGENT_SESSION_DIR": filepath.Join(s.cfg.SharedDir, "pi", "agent-session-dir"),
		},
	})
	if err != nil {
		return nil, err
	}
	row := &model.Container{
		ID:         rt.ID,
		UserID:     uc.User.ID,
		Name:       rt.Name,
		Backend:    rt.Backend,
		BackendRef: rt.BackendRef,
		Status:     rt.Status,
		Workdir:    rt.Workdir,
	}
	if err := s.store.CreateContainer(row); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Server) handleContainersPage(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	containers, err := s.store.ListContainers(uc.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to list containers")
		return
	}
	counts := map[string]int{}
	for _, c := range containers {
		n, _ := s.store.CountChatsUsingContainer(uc.User.ID, c.ID)
		counts[c.ID] = n
	}
	views.ContainersPage(containers, counts, uc.User.Username, "").Render(r.Context(), w)
}

func (s *Server) handleCreateContainer(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) {
		return
	}
	uc := auth.UserFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "malformed form")
		return
	}
	name := r.FormValue("name")
	if name == "" {
		name = "bulagent-manual"
	}
	rt, err := s.backend.CreateContainer(executor.ContainerSpec{Name: name})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to create container: "+err.Error())
		return
	}
	row := &model.Container{
		ID: rt.ID, UserID: uc.User.ID, Name: rt.Name, Backend: rt.Backend,
		BackendRef: rt.BackendRef, Status: rt.Status, Workdir: rt.Workdir,
	}
	if err := s.store.CreateContainer(row); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to persist container")
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func (s *Server) handleContainerDetail(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	c, err := s.store.GetContainer(uc.User.ID, r.PathValue("id"))
	if err != nil || c == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "container not found")
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteContainer(w http.ResponseWriter, r *http.Request) {
	if !s.requirePOST(w, r) && r.Method != http.MethodDelete {
		return
	}
	uc := auth.UserFromContext(r.Context())
	id := r.PathValue("id")
	// Refuse if chats still reference it (§9.2, cascade DECIDE: refuse).
	n, _ := s.store.CountChatsUsingContainer(uc.User.ID, id)
	if n > 0 {
		writeError(w, r, http.StatusConflict, "in_use", "container still used by chats")
		return
	}
	if err := s.store.DeleteContainer(uc.User.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, r, http.StatusNotFound, "not_found", "container not found")
		} else {
			writeError(w, r, http.StatusInternalServerError, "internal", "failed to delete container")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleContainerStart(w http.ResponseWriter, r *http.Request) {
	s.containerAction(w, r, "start")
}

func (s *Server) handleContainerStop(w http.ResponseWriter, r *http.Request) {
	s.containerAction(w, r, "stop")
}

func (s *Server) handleContainerRestart(w http.ResponseWriter, r *http.Request) {
	s.containerAction(w, r, "restart")
}

func (s *Server) containerAction(w http.ResponseWriter, r *http.Request, action string) {
	if !s.requirePOST(w, r) {
		return
	}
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
	switch action {
	case "start":
		err = s.backend.StartContainer(rt.ID)
	case "stop":
		err = s.backend.StopContainer(rt.ID)
	case "restart":
		if err = s.backend.StopContainer(rt.ID); err == nil {
			err = s.backend.StartContainer(rt.ID)
		}
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "container "+action+" failed: "+err.Error())
		return
	}
	status := "running"
	if action == "stop" {
		status = "stopped"
	}
	s.store.UpdateContainerStatus(uc.User.ID, c.ID, status)
	http.Redirect(w, r, "/containers", http.StatusSeeOther)
}

func (s *Server) handleAPIContainers(w http.ResponseWriter, r *http.Request) {
	uc := auth.UserFromContext(r.Context())
	containers, err := s.store.ListContainers(uc.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "failed to list containers")
		return
	}
	writeJSON(w, http.StatusOK, containers)
}
