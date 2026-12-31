// Package agenthook is the command that agent tools run on their lifecycle events
// (`mabu hook <tool>`). It passes the event to the running daemon and, on SessionStart
// inside a Mabuchii pane, optionally emits compact `mabu prime` context.
// It must never harm the tool: no error, no waiting, fail-open on every path.
package agenthook

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	// SocketEnv and MabSocketEnv name the daemon that started the pane. SocketOff means there is none.
	SocketEnv    = "MABUCHII_HOOK_SOCKET"
	MabSocketEnv = "MAB_HOOK_SOCKET"
	SocketOff    = "off"

	// Limit is the longest the command may take for event forwarding, whatever happens.
	Limit = 400 * time.Millisecond

	maxInput = 16 << 20
)

// passed are the fields of a tool's event that Mabuchii uses. Everything else, such as
// tool inputs and outputs, stays in the tool.
var passed = []string{
	"hook_event_name", "hookEventName",
	"session_id", "sessionId", "conversationId", "prompt_id", "promptId", "turn_id", "turnId", "agent_id",
	"agent_type", "subagent_type", "agent_transcript_path", "description", "name",
	"transcript_path", "transcriptPath",
	"prompt", "lastUserInput", "invocationNum",
	"last_assistant_message", "prompt_response", "response",
	"background_tasks", "fullyIdle",
	"notification_type", "terminationReason", "reason", "busy",
}

// Run handles one event and always returns; the caller then exits with 0.
func Run(args []string, in io.Reader, getenv func(string) string) {
	RunWithOut(args, in, os.Stdout, getenv)
}

// RunWithOut handles one event, writing optional SessionStart hook output to out.
func RunWithOut(args []string, in io.Reader, out io.Writer, getenv func(string) string) {
	if len(args) == 0 {
		return
	}
	type sendResult struct {
		pane  string
		event map[string]json.RawMessage
	}
	done := make(chan sendResult, 1)
	go func() {
		defer func() { _ = recover() }()
		pane, event := send(args[0], in, getenv)
		done <- sendResult{pane: pane, event: event}
	}()
	var res sendResult
	select {
	case res = <-done:
	case <-time.After(Limit):
		return
	}
	if out == nil || res.pane == "" || !isSessionStartEvent(res.event) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionStartLimit)
	defer cancel()
	payloadCh := make(chan []byte, 1)
	go func() {
		defer func() { _ = recover() }()
		payloadCh <- buildSessionStartPayload(ctx, res.pane, getenv)
	}()
	select {
	case payload := <-payloadCh:
		if len(payload) > 0 {
			_, _ = out.Write(payload)
		}
	case <-ctx.Done():
	}
}

func send(tool string, in io.Reader, getenv func(string) string) (string, map[string]json.RawMessage) {
	pane := domain.EnvFrom(getenv, "PANE_ID")
	if pane == "" {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxInput))
	if err != nil {
		return pane, nil
	}
	var event map[string]json.RawMessage
	if json.Unmarshal(raw, &event) != nil {
		return pane, nil
	}
	sock := socketPath(getenv)
	if sock == "" {
		return pane, event
	}
	params := map[string]any{"harness": tool, "paneId": pane}
	if getenv("CLAUDE_CODE_SESSION_KIND") == "bg" {
		params["detached"] = true // it has the environment of whoever started Claude's own daemon
	}
	for _, key := range passed {
		if v, ok := event[key]; ok {
			params[key] = v
		}
	}
	for key, env := range map[string]string{"taskId": "TASK_ID", "laneId": "LANE_ID"} {
		if v := domain.EnvFrom(getenv, env); v != "" {
			params[key] = v
		}
	}
	line, err := json.Marshal(map[string]any{"id": 1, "method": "agent.hook", "params": params})
	if err != nil {
		return pane, event
	}
	conn, err := net.DialTimeout("unix", sock, Limit/2)
	if err != nil {
		return pane, event
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(Limit / 2))
	// The answer of the daemon is not awaited: the tool should not wait for Mabuchii's work.
	_, _ = conn.Write(append(line, '\n'))
	return pane, event
}

// socketPath is the daemon of the pane. Panes that started before the daemon set
// SocketEnv use the default place, by the same rule as daemon.DefaultSocketPath.
func socketPath(getenv func(string) string) string {
	switch sock := domain.EnvFrom(getenv, "HOOK_SOCKET"); sock {
	case "":
	case SocketOff:
		return ""
	default:
		return sock
	}
	if sock := domain.EnvFrom(getenv, "SOCKET"); sock != "" {
		return sock
	}
	db := domain.EnvFrom(getenv, "DB")
	if db == "" || db == ":memory:" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		db = domain.DefaultDBPath(home)
	}
	name := "mabuchii.sock"
	if filepath.Base(db) == "bright.db" {
		name = "bright.sock"
	}
	return filepath.Join(filepath.Dir(db), name)
}
