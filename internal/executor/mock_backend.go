package executor

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// MockBackend keeps containers in memory and yields canned agent events.
// Used to test routing, the SSE protocol and view rendering without pi or Docker.
type MockBackend struct {
	mu         sync.Mutex
	containers map[string]Container
}

func NewMockBackend() *MockBackend {
	return &MockBackend{containers: map[string]Container{}}
}

func (m *MockBackend) Name() string { return "mock" }

func (m *MockBackend) CreateContainer(spec ContainerSpec) (Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := newExecID()
	c := Container{
		ID:         id,
		Name:       spec.Name,
		Backend:    "mock",
		BackendRef: "mock://" + id,
		Status:     "created",
		Workdir:    spec.Workdir,
		CreatedAt:  time.Now().Unix(),
	}
	m.containers[id] = c
	return c, nil
}

func (m *MockBackend) GetContainer(id string) (Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.containers[id]
	if !ok {
		return Container{}, fmt.Errorf("container %s not found", id)
	}
	return c, nil
}

func (m *MockBackend) ListContainers(userID string) ([]Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Container
	for _, c := range m.containers {
		out = append(out, c)
	}
	return out, nil
}

func (m *MockBackend) StartContainer(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.containers[id]
	if !ok {
		return fmt.Errorf("container %s not found", id)
	}
	c.Status = "running"
	m.containers[id] = c
	return nil
}

func (m *MockBackend) StopContainer(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.containers[id]
	if !ok {
		return fmt.Errorf("container %s not found", id)
	}
	c.Status = "stopped"
	m.containers[id] = c
	return nil
}

func (m *MockBackend) RemoveContainer(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.containers[id]; !ok {
		return fmt.Errorf("container %s not found", id)
	}
	delete(m.containers, id)
	return nil
}

func (m *MockBackend) OpenAgentSession(c Container, opts AgentTurnOptions) (AgentSession, error) {
	return &mockSession{container: c, opts: opts}, nil
}

func (m *MockBackend) ReadFile(c Container, path string) ([]byte, error) {
	return nil, fmt.Errorf("mock backend has no filesystem")
}

func (m *MockBackend) ListDir(c Container, path string) ([]DirEntry, error) {
	return nil, nil
}

// ExecInteractive yields a fake echo shell so the terminal flow can be
// exercised end-to-end without Docker (integration tests use this).
func (m *MockBackend) ExecInteractive(c Container, cmd []string) (io.ReadCloser, io.WriteCloser, error) {
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		pr.Close()
	}()
	return pr, &mockStdin{pw: pw, done: done}, nil
}

// mockStdin echoes written bytes back so terminal round-trips are testable.
type mockStdin struct {
	pw   *io.PipeWriter
	done chan struct{}
	once sync.Once
}

func (s *mockStdin) Write(b []byte) (int, error) {
	return s.pw.Write(b)
}

func (s *mockStdin) Close() error {
	var err error
	s.once.Do(func() {
		err = s.pw.CloseWithError(io.EOF)
		close(s.done)
	})
	return err
}

func (m *MockBackend) ListModels() ([]ModelInfo, error) {
	return []ModelInfo{
		{Provider: "mock", ID: "default", Name: "Mock Model", PickerID: "mock/default"},
	}, nil
}

type mockSession struct {
	container Container
	opts      AgentTurnOptions
	closed    bool
	sessID    string
}

func (s *mockSession) SessionID() string {
	if s.sessID == "" {
		s.sessID = "mock-session-" + s.opts.ChatID
	}
	return s.sessID
}

// Send yields a canned turn: thinking, text deltas, a tool call + result, done.
func (s *mockSession) Send(prompt string, steer bool) (<-chan AgentEvent, error) {
	out := make(chan AgentEvent, 16)
	go func() {
		defer close(out)
		out <- AgentEvent{Type: "session", Text: s.SessionID()}
		out <- AgentEvent{Type: "thinking", Text: "Thinking about: " + prompt}
		out <- AgentEvent{Type: "text-delta", Text: "Hello! I am the mock agent."}
		out <- AgentEvent{Type: "tool-call", Tool: "bash", Text: "echo hello"}
		time.Sleep(5 * time.Millisecond)
		out <- AgentEvent{Type: "tool-result", Tool: "bash", Text: "hello"}
		out <- AgentEvent{Type: "text-delta", Text: " Done — how can I help with your project?"}
		out <- AgentEvent{Type: "done"}
	}()
	return out, nil
}

func (s *mockSession) Abort() {}

func (s *mockSession) Close() { s.closed = true }
