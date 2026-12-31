package executor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestMockContainerLifecycle(t *testing.T) {
	m := NewMockBackend()
	c, err := m.CreateContainer(ContainerSpec{Name: "n", Workdir: "/tmp/w"})
	if err != nil || c.ID == "" || c.Status != "created" {
		t.Fatalf("create: %v %+v", err, c)
	}
	if err := m.StartContainer(c.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	got, err := m.GetContainer(c.ID)
	if err != nil || got.Status != "running" {
		t.Fatalf("status after start: %v %+v", err, got)
	}
	if err := m.StopContainer(c.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	got, _ = m.GetContainer(c.ID)
	if got.Status != "stopped" {
		t.Fatalf("status after stop: %q", got.Status)
	}
	list, err := m.ListContainers("user")
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %+v", err, list)
	}
	if err := m.RemoveContainer(c.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := m.GetContainer(c.ID); err == nil {
		t.Fatal("removed container must not resolve")
	}
	if err := m.StartContainer("missing"); err == nil {
		t.Fatal("start missing must fail")
	}
}

func TestMockAgentTurnStream(t *testing.T) {
	m := NewMockBackend()
	c, _ := m.CreateContainer(ContainerSpec{Name: "n", Workdir: "/tmp/w"})
	sess, err := m.OpenAgentSession(c, AgentTurnOptions{ChatID: "chat1"})
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	defer sess.Close()

	events, err := sess.Send("hello", false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	seen := map[string]bool{}
	gotDone := false
	timeout := time.After(2 * time.Second)
loop:
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				break loop
			}
			seen[ev.Type] = true
			if ev.Type == "done" {
				gotDone = true
				break loop
			}
		case <-timeout:
			t.Fatal("turn stream did not finish in time")
		}
	}
	if !gotDone {
		t.Fatal("turn must end with done event")
	}
	for _, want := range []string{"session", "thinking", "text-delta", "tool-call", "tool-result"} {
		if !seen[want] {
			t.Fatalf("expected %q event in stream, got %v", want, seen)
		}
	}
}

func TestNormalizeRPCDefensive(t *testing.T) {
	for _, msg := range []map[string]any{
		{"type": "text-delta", "text": "hi"},
		{"type": "text_delta", "delta": "hi"},
		{"type": "delta", "content": "hi"},
	} {
		ev, done := normalizeRPC(msg, "p1")
		if ev == nil || ev.Type != "text-delta" || ev.Text != "hi" || done {
			t.Fatalf("variant %v -> %+v done=%v", msg, ev, done)
		}
	}
	ev, _ := normalizeRPC(map[string]any{"type": "tool_call", "toolName": "bash", "input": "ls"}, "p1")
	if ev == nil || ev.Type != "tool-call" || ev.Tool != "bash" {
		t.Fatalf("tool call: %+v", ev)
	}
	ev, done := normalizeRPC(map[string]any{"id": "p1", "success": true}, "p1")
	if ev != nil || !done {
		t.Fatalf("success response must end turn: %+v done=%v", ev, done)
	}
	ev, done = normalizeRPC(map[string]any{"id": "p1", "success": false, "error": "boom"}, "p1")
	if ev == nil || ev.Type != "error" || ev.Text != "boom" || !done {
		t.Fatalf("error response: %+v done=%v", ev, done)
	}
	ev, done = normalizeRPC(map[string]any{"id": "other", "success": true}, "p1")
	if ev != nil || done {
		t.Fatalf("foreign response must be ignored: %+v done=%v", ev, done)
	}
	if ev, _ := normalizeRPC(map[string]any{"type": "widget"}, "p1"); ev != nil {
		t.Fatalf("unknown type must be skipped: %+v", ev)
	}
}

// stubConn builds an rpcConn whose reader yields the given lines.
func stubConn(t *testing.T, lines ...string) (*rpcConn, *strings.Builder) {
	t.Helper()
	w := &strings.Builder{}
	r := io.MultiReader(strings.NewReader(strings.Join(lines, "\n") + "\n"), strings.NewReader(""))
	c := newRPCConn(nopWriteCloser{w}, r, func() {}, func() {})
	return c, w
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func TestRPCRequestResponse(t *testing.T) {
	c, w := stubConn(t, `{"id":"fixed-id","success":true,"data":{"models":[{"provider":"anthropic","id":"claude-x","name":"Claude X","reasoning":true}]}}`)
	if err := c.request(map[string]any{"id": "fixed-id", "type": "get_available_models"}); err != nil {
		t.Fatalf("request: %v", err)
	}
	if !strings.Contains(w.String(), `"type":"get_available_models"`) {
		t.Fatalf("request line not written: %q", w.String())
	}
	resp, err := c.waitFor("fixed-id")
	if err != nil {
		t.Fatalf("waitFor: %v", err)
	}
	if ok, _ := resp["success"].(bool); !ok {
		t.Fatalf("expected success: %+v", resp)
	}
}

func TestGetAvailableModelsStub(t *testing.T) {
	// Drive the confirmed envelope manually: request with a known id, stub the
	// response echoing it.
	w := &strings.Builder{}
	r := strings.NewReader(`{"id":"known","success":true,"data":{"models":[{"provider":"anthropic","id":"claude-x","name":"Claude X","reasoning":true}]}}` + "\n")
	c := newRPCConn(nopWriteCloser{w}, r, func() {}, func() {})
	if err := c.request(map[string]any{"id": "known", "type": "get_available_models"}); err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := c.waitFor("known")
	if err != nil {
		t.Fatalf("waitFor: %v", err)
	}
	data, _ := resp["data"].(map[string]any)
	raw, _ := json.Marshal(data)
	var payload struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Models) != 1 || payload.Models[0].Provider != "anthropic" || payload.Models[0].ID != "claude-x" {
		t.Fatalf("models: %+v", payload.Models)
	}
}

func TestGetAvailableModelsFailurePropagation(t *testing.T) {
	// open() fails -> error propagated.
	_, err := GetAvailableModels(context.Background(), func() (*rpcConn, error) {
		return nil, errors.New("spawn failed")
	})
	if err == nil || !strings.Contains(err.Error(), "spawn failed") {
		t.Fatalf("expected spawn error, got %v", err)
	}
}