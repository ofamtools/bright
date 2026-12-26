// Package faketalk writes made-up Claude Code conversations for tests.
package faketalk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Talk is one conversation on disk.
type Talk struct {
	t    testing.TB
	path string
}

// New is a conversation below a home directory. The file is there after its first line.
func New(t testing.TB, home, session string) Talk {
	t.Helper()
	path := filepath.Join(home, ".claude", "projects", "-work", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return Talk{t, path}
}

func (f Talk) Path() string { return f.path }

func (f Talk) line(v map[string]any) {
	f.t.Helper()
	file, err := os.OpenFile(f.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if err := json.NewEncoder(file).Encode(v); err != nil {
		f.t.Fatal(err)
	}
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

// Ask is a prompt of the person.
func (f Talk) Ask(id, text string, at time.Time) {
	f.line(map[string]any{"type": "user", "promptId": id, "timestamp": stamp(at), "message": map[string]any{"content": text}})
}

// Wait puts a prompt in line while the agent works. Ask or Queue takes it out.
func (f Talk) Wait(text string, at time.Time) {
	f.line(map[string]any{"type": "queue-operation", "operation": "enqueue", "content": text, "timestamp": stamp(at)})
}

// TakeBack is the person who takes all waiting prompts out of the line.
func (f Talk) TakeBack() {
	f.line(map[string]any{"type": "queue-operation", "operation": "popAll", "timestamp": stamp(time.Now())})
}

// Queue is a prompt that was sent while the agent worked.
func (f Talk) Queue(id, text string, at time.Time) {
	f.line(map[string]any{"type": "attachment", "uuid": id, "timestamp": stamp(at),
		"attachment": map[string]any{"type": "queued_command", "commandMode": "prompt", "source_uuid": id, "prompt": text, "timestamp": stamp(at)}})
}

// Say is a text of the agent on the way, and Answer its last one.
func (f Talk) Say(id, text string)    { f.write(id, "tool_use", text) }
func (f Talk) Answer(id, text string) { f.write(id, "end_turn", text) }

func (f Talk) write(id, stop, text string) {
	f.line(map[string]any{"type": "assistant", "timestamp": stamp(time.Now()),
		"message": map[string]any{"id": id, "stop_reason": stop, "content": []any{map[string]any{"type": "text", "text": text}}}})
}
