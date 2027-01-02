// Package executor abstracts container runtimes and agent sessions.
package executor

import (
	"crypto/rand"
	"encoding/hex"
	"io"
)

func newExecID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// ContainerSpec describes a container to create.
type ContainerSpec struct {
	Name          string
	Image         string // docker only
	Workdir       string // host path → mounted at /workspace
	Env           map[string]string
	CPUs          float64
	MemMB         int64
	SharedVolumes []SharedVolumeMount
}

// SharedVolumeMount is a host↔container path bind.
type SharedVolumeMount struct {
	HostPath      string
	ContainerPath string
	ReadOnly      bool
}

// Container is a runtime container handle (executor-side).
type Container struct {
	ID         string
	Name       string
	Backend    string // "docker" | "local"
	BackendRef string
	Status     string // "created"|"running"|"stopped"|"error"
	Workdir    string
	CreatedAt  int64
	LastUsedAt int64
}

// AgentTurnOptions configures a pi turn.
type AgentTurnOptions struct {
	ChatID             string
	PiSessionID        string // resume; empty = create
	SessionDir         string // pi session dir (shared default, §8)
	Model              string
	Cwd                string // workdir inside the runtime
	SystemPromptAppend string
}

// DirEntry is a directory listing entry.
type DirEntry struct {
	Name    string
	IsDir   bool
	Size    int64
	ModTime int64
}

// AgentEvent is a normalized pi rpc event (rendered to HTML by templ).
type AgentEvent struct {
	Type    string // "text-delta"|"tool-call"|"tool-result"|"thinking"|"error"|"done"|"usage"|"session"
	Text    string
	Tool    string
	Payload map[string]any
}

// AgentSession is a live pi rpc session inside a container/host dir.
type AgentSession interface {
	Send(prompt string, steer bool) (<-chan AgentEvent, error)
	Abort()
	Close()
	// SessionID returns the pi session id after the first turn (for chats.pi_session_id).
	SessionID() string
}

// ExecutorBackend is the single interface isolating all runtime plumbing.
type ExecutorBackend interface {
	CreateContainer(spec ContainerSpec) (Container, error)
	GetContainer(id string) (Container, error)
	ListContainers(userID string) ([]Container, error)
	StartContainer(id string) error
	StopContainer(id string) error
	RemoveContainer(id string) error
	OpenAgentSession(c Container, opts AgentTurnOptions) (AgentSession, error)
	ReadFile(c Container, path string) ([]byte, error)
	ListDir(c Container, path string) ([]DirEntry, error)
	// ListModels queries pi for available models (best-effort).
	ListModels() ([]ModelInfo, error)
	// ExecInteractive opens a raw interactive TTY session (docker exec -it /
	// host shell). The returned streams are the raw container stdio; the
	// caller (browser terminal) owns the lifecycle and must Close.
	ExecInteractive(c Container, cmd []string) (io.ReadCloser, io.WriteCloser, error)
	Name() string
}

// ModelInfo mirrors model.ModelInfo to avoid an import cycle concern;
// it is the executor-side view of pi's model catalog.
type ModelInfo struct {
	Provider    string `json:"provider"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Reasoning   bool   `json:"reasoning"`
	PickerID    string `json:"picker_id"`
	ThinkingMap any    `json:"thinkingLevelMap,omitempty"`
}
