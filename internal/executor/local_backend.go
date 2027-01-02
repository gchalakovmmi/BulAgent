package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// LocalBackend runs the real pi on the host; a "container" is a directory
// under data/local-containers/<id>/ with meta.json. Requires pi on the host.
type LocalBackend struct {
	dataDir    string // data/local-containers parent
	sharedDir  string // data/shared root
	piBin      string
	sessionDir string // shared pi session dir (§8 DECIDE: shared default)
}

func NewLocalBackend(dataDir, sharedDir, piBin string) *LocalBackend {
	if piBin == "" {
		piBin = "pi"
	}
	return &LocalBackend{
		dataDir:    filepath.Join(dataDir, "local-containers"),
		sharedDir:  sharedDir,
		piBin:      piBin,
		sessionDir: filepath.Join(sharedDir, "pi", "agent-session-dir"),
	}
}

func (l *LocalBackend) Name() string { return "local" }

// Available reports whether pi can actually run here.
func (l *LocalBackend) Available() bool {
	_, err := exec.LookPath(l.piBin)
	return err == nil
}

type localMeta struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Status    string            `json:"status"`
	Workdir   string            `json:"workdir"`
	CreatedAt int64             `json:"createdAt"`
	Env       map[string]string `json:"env"`
}

func (l *LocalBackend) metaPath(id string) string {
	return filepath.Join(l.dataDir, id, "meta.json")
}

func (l *LocalBackend) CreateContainer(spec ContainerSpec) (Container, error) {
	id := newExecID()
	dir := filepath.Join(l.dataDir, id)
	workdir := spec.Workdir
	if workdir == "" {
		workdir = filepath.Join(dir, "workspace")
	}
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		return Container{}, err
	}
	meta := localMeta{
		ID:        id,
		Name:      spec.Name,
		Status:    "created",
		Workdir:   workdir,
		CreatedAt: time.Now().Unix(),
		Env:       spec.Env,
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return Container{}, err
	}
	if err := os.WriteFile(l.metaPath(id), raw, 0o600); err != nil {
		return Container{}, err
	}
	return l.toContainer(&meta), nil
}

func (l *LocalBackend) toContainer(meta *localMeta) Container {
	return Container{
		ID:         meta.ID,
		Name:       meta.Name,
		Backend:    "local",
		BackendRef: filepath.Join(l.dataDir, meta.ID),
		Status:     meta.Status,
		Workdir:    meta.Workdir,
		CreatedAt:  meta.CreatedAt,
	}
}

func (l *LocalBackend) loadMeta(id string) (*localMeta, error) {
	raw, err := os.ReadFile(l.metaPath(id))
	if err != nil {
		return nil, fmt.Errorf("container %s: %w", id, err)
	}
	var meta localMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func (l *LocalBackend) saveMeta(meta *localMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(l.metaPath(meta.ID), raw, 0o600)
}

func (l *LocalBackend) GetContainer(id string) (Container, error) {
	meta, err := l.loadMeta(id)
	if err != nil {
		return Container{}, err
	}
	return l.toContainer(meta), nil
}

func (l *LocalBackend) ListContainers(userID string) ([]Container, error) {
	entries, err := os.ReadDir(l.dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Container
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		meta, err := l.loadMeta(e.Name())
		if err != nil {
			continue
		}
		out = append(out, l.toContainer(meta))
	}
	return out, nil
}

func (l *LocalBackend) setStatus(id, status string) error {
	meta, err := l.loadMeta(id)
	if err != nil {
		return err
	}
	meta.Status = status
	return l.saveMeta(meta)
}

// StartContainer marks the container running (local "containers" are just dirs).
func (l *LocalBackend) StartContainer(id string) error { return l.setStatus(id, "running") }

func (l *LocalBackend) StopContainer(id string) error { return l.setStatus(id, "stopped") }

func (l *LocalBackend) RemoveContainer(id string) error {
	dir := filepath.Join(l.dataDir, id)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// OpenAgentSession spawns pi --mode rpc on the host.
func (l *LocalBackend) OpenAgentSession(c Container, opts AgentTurnOptions) (AgentSession, error) {
	if !l.Available() {
		return nil, fmt.Errorf("pi binary %q not found on this host — use the mock backend or deploy to a pi host", l.piBin)
	}
	meta, err := l.loadMeta(c.ID)
	if err != nil {
		return nil, err
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd = meta.Workdir
	}
	env := []string{
		"PI_CODING_AGENT_DIR=" + filepath.Join(l.sharedDir, "pi"),
		"PI_CODING_AGENT_SESSION_DIR=" + l.sessionDir,
	}
	for k, v := range meta.Env {
		env = append(env, k+"="+v)
	}
	os.MkdirAll(l.sessionDir, 0o700)
	piOpts := piRPCOptions{
		Bin:                l.piBin,
		SessionID:          opts.PiSessionID,
		SessionDir:         l.sessionDir,
		Model:              opts.Model,
		SystemPromptAppend: opts.SystemPromptAppend,
		Cwd:                cwd,
		Env:                env,
	}
	sess, err := openPiAgentSession(func() (*rpcConn, error) {
		return startHostRPC(context.Background(), piOpts)
	}, opts.PiSessionID)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

func (l *LocalBackend) ReadFile(c Container, path string) ([]byte, error) {
	return os.ReadFile(filepath.Join(c.Workdir, path))
}

func (l *LocalBackend) ListDir(c Container, path string) ([]DirEntry, error) {
	entries, err := os.ReadDir(filepath.Join(c.Workdir, path))
	if err != nil {
		return nil, err
	}
	var out []DirEntry
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, DirEntry{Name: e.Name(), IsDir: e.IsDir(), Size: info.Size(), ModTime: info.ModTime().Unix()})
	}
	return out, nil
}

// ExecInteractive runs a host shell for the browser terminal. Same trust
// model as the rest of the local backend: it runs on the host, not sandboxed.
func (l *LocalBackend) ExecInteractive(c Container, cmd []string) (io.ReadCloser, io.WriteCloser, error) {
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}
	full := exec.Command(cmd[0], cmd[1:]...)
	full.Dir = c.Workdir
	stdin, err := full.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	stdout, err := full.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	full.Stderr = io.Discard
	if err := full.Start(); err != nil {
		return nil, nil, fmt.Errorf("exec: %w", err)
	}
	return stdout, stdin, nil
}

// ListModels queries pi for its model catalog (confirmed discovery envelope).
func (l *LocalBackend) ListModels() ([]ModelInfo, error) {
	if !l.Available() {
		return nil, errors.New("pi not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return GetAvailableModels(ctx, func() (*rpcConn, error) {
		return startHostRPC(ctx, piRPCOptions{Bin: l.piBin, NoSession: true})
	})
}
