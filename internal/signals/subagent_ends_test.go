package signals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// A failed notice and a finished call stay for the given time; a permission request marks the
// background subagent that it names, until that one writes again.
func TestSubagentEndsAndPermissionRequests(t *testing.T) {
	ex := NewExtractor(openTestStore(t))
	dir := t.TempDir()
	parent := filepath.Join(dir, "session.jsonl")
	child := filepath.Join(dir, "session", "subagents", "agent-abc123.jsonl")
	if err := os.MkdirAll(filepath.Dir(child), 0o700); err != nil {
		t.Fatal(err)
	}
	appendTo := func(path, line string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	stamp := at.Format(time.RFC3339)
	appendTo(child, `{}`)
	appendTo(parent, `{"type":"assistant","timestamp":"`+stamp+`","message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"description":"Review","run_in_background":true}},{"type":"tool_use","id":"t2","name":"Agent","input":{"description":"Search"}}]}}`)
	appendTo(parent, `{"type":"user","timestamp":"`+stamp+`","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"Async agent launched. agentId: abc123"}]}}`)
	scan := func() { ex.ScanTranscriptSubagents("p", "claude", parent) }
	states := func(now time.Time) map[string]domain.SubagentState {
		out := map[string]domain.SubagentState{}
		for _, s := range ex.ListedSubagents(now, 8*time.Second) {
			out[s.Name] = s.State
		}
		return out
	}
	scan()

	raw, _ := json.Marshal(map[string]any{"harness": "claude", "paneId": "p", "hook_event_name": "PermissionRequest",
		"agent_id": "abc123", "agent_type": "general-purpose", "transcript_path": parent})
	ev, err := ParseHookPayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	ex.IngestHook(context.Background(), ev)
	if got := states(at); len(got) != 2 || got["Review"] != domain.SubagentNeedsInput {
		t.Fatalf("after the request: %v", got)
	}
	appendTo(child, `{"type":"user"}`)
	scan()
	if got := states(at); got["Review"] == domain.SubagentNeedsInput {
		t.Fatalf("after it wrote again: %v", got)
	}

	appendTo(parent, `{"type":"user","timestamp":"`+stamp+`","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"found"}]}}`)
	appendTo(parent, `{"type":"user","timestamp":"`+stamp+`","message":{"content":"<task-notification><task-id>abc123</task-id><status>failed</status></task-notification>"}}`)
	scan()
	if got := states(at.Add(7 * time.Second)); got["Review"] != domain.SubagentFailed || got["Search"] != domain.SubagentDone {
		t.Fatalf("within the time: %v", got)
	}
	if len(ex.SubagentsForPane("p")) != 0 {
		t.Fatalf("ended ones are not active: %+v", ex.SubagentsForPane("p"))
	}
	if got := states(at.Add(8 * time.Second)); len(got) != 0 {
		t.Fatalf("after the time: %v", got)
	}
}
