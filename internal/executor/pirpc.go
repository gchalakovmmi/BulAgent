package executor

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// pi --mode rpc wire format (JSONL over stdio).
// Request:  {"id": "<chosen>", "type": "<verb>", ...args}
// Response: {"id": "<echoed>", "success": true|false, "data": {...}, "error": "..."}
//
// The discovery envelope (get_available_models) is confirmed. Prompt/streaming
// event shapes are NOT confirmed in the build environment (no pi there) —
// normalizeRPC below is written defensively over the known envelope and must
// be verified against a real transcript on the target host (§8, §15).

// rpcConn is the JSONL transport over any request/response stream
// (host process stdio, docker exec attach).
type rpcConn struct {
	w     io.WriteCloser
	scan  *bufio.Scanner
	mu    sync.Mutex
	seq   int
	abort func()
	close func()
}

func newRPCConn(w io.WriteCloser, r io.Reader, abort, closeFn func()) *rpcConn {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	return &rpcConn{w: w, scan: scanner, abort: abort, close: closeFn}
}

func (c *rpcConn) nextID(prefix string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	b := make([]byte, 4)
	rand.Read(b)
	return fmt.Sprintf("%s-%d-%s", prefix, c.seq, hex.EncodeToString(b))
}

// request sends one JSONL request line.
func (c *rpcConn) request(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(line)
	return err
}

// readLine reads one JSONL response as a generic map (shape-agnostic).
func (c *rpcConn) readLine() (map[string]any, error) {
	for c.scan.Scan() {
		line := strings.TrimSpace(c.scan.Text())
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue // skip non-JSON noise lines
		}
		return m, nil
	}
	if err := c.scan.Err(); err != nil {
		return nil, err
	}
	return nil, io.EOF
}

// waitFor reads responses until one echoes the given id.
func (c *rpcConn) waitFor(id string) (map[string]any, error) {
	for {
		m, err := c.readLine()
		if err != nil {
			return nil, err
		}
		if got, _ := m["id"].(string); got == id {
			return m, nil
		}
		return nil, fmt.Errorf("unexpected response id %q while waiting for %q", m["id"], id)
	}
}

// Close terminates the transport.
func (c *rpcConn) Close() {
	if c.close != nil {
		c.close()
	}
}

// GetAvailableModels performs the confirmed discovery call:
// {"id":"discovery","type":"get_available_models"} → data.models[] with
// provider, id, name, reasoning, thinkingLevelMap.
func GetAvailableModels(ctx context.Context, open func() (*rpcConn, error)) ([]ModelInfo, error) {
	client, err := open()
	if err != nil {
		return nil, err
	}
	defer client.Close() //nolint
	id := client.nextID("discovery")
	if err := client.request(map[string]any{"id": id, "type": "get_available_models"}); err != nil {
		return nil, err
	}
	resp, err := client.waitFor(id)
	if err != nil {
		return nil, err
	}
	if success, _ := resp["success"].(bool); !success {
		msg, _ := resp["error"].(string)
		if msg == "" {
			msg = "pi rpc discovery failed"
		}
		return nil, errors.New(msg)
	}
	data, _ := resp["data"].(map[string]any)
	if data == nil {
		return nil, nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	out := payload.Models
	for i := range out {
		if out[i].PickerID == "" && out[i].Provider != "" {
			out[i].PickerID = out[i].Provider + "/" + out[i].ID
		}
	}
	return out, nil
}

// piAgentSession is an AgentSession backed by a long-lived pi --mode rpc stream.
type piAgentSession struct {
	conn      *rpcConn
	sessionID string
	abortMu   sync.Mutex
	aborted   bool
}

func openPiAgentSession(open func() (*rpcConn, error), sessionID string) (*piAgentSession, error) {
	conn, err := open()
	if err != nil {
		return nil, err
	}
	return &piAgentSession{conn: conn, sessionID: sessionID}, nil
}

func (s *piAgentSession) SessionID() string { return s.sessionID }

// Send writes a prompt request and streams normalized events on the channel.
// The prompt request verb is "prompt" (UNVERIFIED — see normalizeRPC doc).
func (s *piAgentSession) Send(prompt string, steer bool) (<-chan AgentEvent, error) {
	s.abortMu.Lock()
	s.aborted = false
	s.abortMu.Unlock()

	id := s.conn.nextID("prompt")
	req := map[string]any{"id": id, "type": "prompt", "prompt": prompt, "text": prompt, "content": prompt}
	if steer {
		req["steer"] = true
	}
	if err := s.conn.request(req); err != nil {
		return nil, fmt.Errorf("send prompt: %w", err)
	}

	out := make(chan AgentEvent, 64)
	go func() {
		defer close(out)
		var done bool
		for !done {
			msg, err := s.conn.readLine()
			if err != nil {
				s.abortMu.Lock()
				aborted := s.aborted
				s.abortMu.Unlock()
				if !aborted {
					out <- AgentEvent{Type: "error", Text: fmt.Sprintf("pi rpc stream ended: %v", err)}
				}
				out <- AgentEvent{Type: "done"}
				return
			}
			ev, isDone := normalizeRPC(msg, id)
			if ev != nil {
				out <- *ev
			}
			if isDone {
				done = true
			}
		}
		out <- AgentEvent{Type: "done"}
	}()
	return out, nil
}

func (s *piAgentSession) Abort() {
	s.abortMu.Lock()
	s.aborted = true
	s.abortMu.Unlock()
	if s.conn.abort != nil {
		s.conn.abort()
	}
}

func (s *piAgentSession) Close() {
	if s.conn.close != nil {
		s.conn.close()
	}
}

// normalizeRPC maps one raw JSONL message to an AgentEvent. Field names are
// matched defensively because the prompt/streaming shapes are unverified in
// this build environment; CONFIRM against a real transcript on the target host.
// Returns the event (nil if not renderable) and whether the turn finished.
func normalizeRPC(msg map[string]any, promptID string) (*AgentEvent, bool) {
	str := func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		return ""
	}

	msgType := str(msg["type"])
	if msgType == "" {
		if msg["success"] != nil {
			msgType = "response"
		}
	}

	switch msgType {
	case "text-delta", "text_delta", "text", "delta":
		text := firstNonEmpty(str(msg["text"]), str(msg["delta"]), str(msg["textDelta"]), str(msg["content"]))
		if text == "" {
			return nil, false
		}
		return &AgentEvent{Type: "text-delta", Text: text}, false

	case "thinking":
		text := firstNonEmpty(str(msg["text"]), str(msg["thinking"]), str(msg["delta"]))
		if text == "" {
			return nil, false
		}
		return &AgentEvent{Type: "thinking", Text: text}, false

	case "tool-call", "tool_call", "toolcall", "tool-start":
		tool := firstNonEmpty(str(msg["tool"]), str(msg["toolName"]), str(msg["name"]))
		return &AgentEvent{Type: "tool-call", Tool: tool,
			Text:    firstNonEmpty(str(msg["args"]), str(msg["input"]), str(msg["command"])),
			Payload: msg}, false

	case "tool-result", "tool_result", "tool-end", "toolresult":
		tool := firstNonEmpty(str(msg["tool"]), str(msg["toolName"]), str(msg["name"]))
		return &AgentEvent{Type: "tool-result", Tool: tool,
			Text:    firstNonEmpty(str(msg["output"]), str(msg["result"]), str(msg["content"])),
			Payload: msg}, false

	case "usage":
		return &AgentEvent{Type: "usage", Payload: msg}, false

	case "error":
		text := firstNonEmpty(str(msg["error"]), str(msg["message"]), str(msg["text"]))
		return &AgentEvent{Type: "error", Text: text, Payload: msg}, false

	case "session":
		sid := firstNonEmpty(str(msg["sessionId"]), str(msg["session_id"]), str(msg["id"]))
		if sid == "" {
			return nil, false
		}
		return &AgentEvent{Type: "session", Text: sid}, false

	case "turn-done", "turn_done", "done", "turn-complete", "prompt-done":
		return nil, true

	case "response":
		if got, _ := msg["id"].(string); got != promptID && promptID != "" {
			return nil, false // response to another request — not renderable
		}
		if success, _ := msg["success"].(bool); !success {
			errMsg := firstNonEmpty(str(msg["error"]), "prompt failed")
			return &AgentEvent{Type: "error", Text: errMsg, Payload: msg}, true
		}
		return nil, true // successful response to the prompt request: turn ended
	}
	return nil, false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// startHostRPC spawns a pi --mode rpc process and wraps its stdio.
type piRPCOptions struct {
	Bin                string
	SessionID          string
	SessionDir         string
	Model              string
	SystemPromptAppend string
	Cwd                string
	Env                []string
	NoSession          bool
}

func startHostRPC(ctx context.Context, opts piRPCOptions) (*rpcConn, error) {
	bin := opts.Bin
	if bin == "" {
		bin = "pi"
	}
	args := []string{"--mode", "rpc"}
	if opts.NoSession {
		args = append(args, "--no-session")
	} else if opts.SessionID != "" {
		args = append(args, "--session-id", opts.SessionID)
	}
	if opts.SessionDir != "" {
		args = append(args, "--session-dir", opts.SessionDir)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.SystemPromptAppend != "" {
		args = append(args, "--append-system-prompt", opts.SystemPromptAppend)
	}
	cctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = opts.Cwd
	cmd.Env = append(cmd.Environ(), opts.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("pi rpc stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("pi rpc stdout: %w", err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start pi rpc: %w", err)
	}
	return newRPCConn(stdin, stdout,
		func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			cancel()
		},
		func() {
			cancel()
			stdin.Close()
			_ = cmd.Wait()
		}), nil
}
