// Package agenthook is the command that agent tools run on their lifecycle events
// (`mabu hook <tool>`). It passes the event to the running daemon and nothing else.
// It must never harm the tool: no output, no error, no waiting, no database.
package agenthook

import (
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

	// Limit is the longest the command may take, whatever happens.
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
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		if len(args) > 0 {
			send(args[0], in, getenv)
		}
	}()
	select {
	case <-done:
	case <-time.After(Limit):
	}
}

func send(tool string, in io.Reader, getenv func(string) string) {
	pane := domain.EnvFrom(getenv, "PANE_ID")
	sock := socketPath(getenv)
	if pane == "" || sock == "" {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxInput))
	if err != nil {
		return
	}
	var event map[string]json.RawMessage
	if json.Unmarshal(raw, &event) != nil {
		return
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
		return
	}
	conn, err := net.DialTimeout("unix", sock, Limit/2)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(Limit / 2))
	// The answer of the daemon is not awaited: the tool should not wait for Mabuchii's work.
	_, _ = conn.Write(append(line, '\n'))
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
