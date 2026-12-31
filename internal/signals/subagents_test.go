package signals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSubagentHookStartStopAndParentLifecycle(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()

	send := func(payload map[string]any) HookIngestResult {
		t.Helper()
		payload["harness"] = "claude"
		payload["paneId"] = "p"
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		ev, err := ParseHookPayload(raw)
		if err != nil {
			t.Fatal(err)
		}
		return p.ex.IngestHook(ctx, ev)
	}

	// SubagentStart registers an ephemeral subagent without mutating the parent pane or creating records.
	res := send(map[string]any{
		"hook_event_name":       "SubagentStart",
		"agent_id":              "sub-1",
		"agent_type":            "Explore",
		"agent_transcript_path": "/tmp/sub-1.jsonl",
	})
	if res.Created != 0 || res.Updated != 0 || res.State != "" {
		t.Fatalf("SubagentStart returned unexpected result: %+v", res)
	}
	got := p.ex.SubagentsForPane("p")
	if len(got) != 1 || got[0].ID != "sub-1" || got[0].Name != "Explore" || got[0].TranscriptPath != "/tmp/sub-1.jsonl" {
		t.Fatalf("after SubagentStart: got %+v", got)
	}

	// Parent Stop with background_tasks keeps the running subagent alive.
	send(map[string]any{
		"hook_event_name":        "Stop",
		"last_assistant_message": "Waiting for Explore.",
		"background_tasks":       []any{map[string]any{"id": "sub-1"}},
	})
	if len(p.ex.SubagentsForPane("p")) != 1 {
		t.Fatalf("Stop with background_tasks cleared active subagent: %+v", p.ex.SubagentsForPane("p"))
	}

	// SubagentStop removes it immediately.
	res = send(map[string]any{
		"hook_event_name": "SubagentStop",
		"agent_id":        "sub-1",
	})
	if res.Created != 0 || res.Updated != 0 || res.State != "" {
		t.Fatalf("SubagentStop returned unexpected result: %+v", res)
	}
	if len(p.ex.SubagentsForPane("p")) != 0 {
		t.Fatalf("after SubagentStop: want empty, got %+v", p.ex.SubagentsForPane("p"))
	}

	// Another subagent is cleared when the parent session ends.
	send(map[string]any{"hook_event_name": "SubagentStart", "agent_id": "sub-2", "description": "Audit"})
	if len(p.ex.SubagentsForPane("p")) != 1 {
		t.Fatalf("expected sub-2 active")
	}
	send(map[string]any{"hook_event_name": "SessionEnd", "reason": "exit"})
	if len(p.ex.SubagentsForPane("p")) != 0 {
		t.Fatalf("SessionEnd must clear active subagents, got %+v", p.ex.SubagentsForPane("p"))
	}

	// Parent Stop with empty background_tasks (final=true) clears lingering hook subagents.
	send(map[string]any{"hook_event_name": "SubagentStart", "agent_id": "sub-3", "agent_type": "Plan"})
	send(map[string]any{
		"hook_event_name":        "Stop",
		"last_assistant_message": "All done.",
		"background_tasks":       []any{},
	})
	if len(p.ex.SubagentsForPane("p")) != 0 {
		t.Fatalf("final Stop must clear hook subagents, got %+v", p.ex.SubagentsForPane("p"))
	}
}

func TestSubagentAntigravityTranscriptLifecycle(t *testing.T) {
	st := openTestStore(t)
	ex := NewExtractor(st)
	dir := t.TempDir()
	txPath := filepath.Join(dir, "transcript.jsonl")

	appendLine := func(line string) {
		t.Helper()
		f, err := os.OpenFile(txPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	// Two parallel invoke_subagent calls (one JSON-quoted like compact transcript, one plain like transcript_full).
	appendLine(`{"type":"PLANNER_RESPONSE","step_index":"10","created_at":"2026-12-31T08:00:00Z","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Codebase Researcher\"","TypeName":"\"research\""}},{"name":"invoke_subagent","args":{"Role":"Test Writer","TypeName":"self"}}]}`)
	appendLine(`{"type":"GENERIC","step_index":"11","status":"DONE","created_at":"2026-12-31T08:00:01Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"conv-111\",\n  \"logAbsoluteUri\": \"file:///tmp/conv-111/transcript.jsonl\"\n}"}`)
	appendLine(`{"type":"GENERIC","step_index":"12","status":"DONE","created_at":"2026-12-31T08:00:02Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"conv-222\",\n  \"logAbsoluteUri\": \"file:///tmp/conv-222/transcript.jsonl\"\n}"}`)

	if !ex.ScanTranscriptSubagents("pane-agy", "antigravity", txPath) {
		t.Fatal("expected first scan to report subagent changes")
	}
	got := ex.SubagentsForPane("pane-agy")
	if len(got) != 2 {
		t.Fatalf("got %d subagents, want 2: %+v", len(got), got)
	}
	if got[0].ID != "conv-111" || got[0].Name != "Codebase Researcher" || got[0].TranscriptPath != "/tmp/conv-111/transcript.jsonl" {
		t.Fatalf("subagent[0] = %+v", got[0])
	}
	if got[1].ID != "conv-222" || got[1].Name != "Test Writer" || got[1].TranscriptPath != "/tmp/conv-222/transcript.jsonl" {
		t.Fatalf("subagent[1] = %+v", got[1])
	}

	// Unchanged file is a no-op fast path.
	if ex.ScanTranscriptSubagents("pane-agy", "antigravity", txPath) {
		t.Fatal("unchanged transcript should not report change")
	}

	// First subagent sends completion SYSTEM_MESSAGE -> conv-111 disappears, conv-222 remains.
	appendLine(`{"type":"SYSTEM_MESSAGE","step_index":"20","created_at":"2026-12-31T08:01:00Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-31T08:01:00Z sender=conv-111 priority=MESSAGE_PRIORITY_HIGH content=Done."}`)
	if !ex.ScanTranscriptSubagents("pane-agy", "antigravity", txPath) {
		t.Fatal("expected completion scan to report change")
	}
	got = ex.SubagentsForPane("pane-agy")
	if len(got) != 1 || got[0].ID != "conv-222" {
		t.Fatalf("after conv-111 completion: got %+v, want only conv-222", got)
	}

	// Parent sends follow-up message to conv-111 -> revives it, then manage_subagents kill_all clears all.
	appendLine(`{"type":"PLANNER_RESPONSE","step_index":"21","created_at":"2026-12-31T08:02:00Z","tool_calls":[{"name":"send_message","args":{"Recipient":"\"conv-111\""}}]}`)
	if !ex.ScanTranscriptSubagents("pane-agy", "antigravity", txPath) || len(ex.SubagentsForPane("pane-agy")) != 2 {
		t.Fatalf("send_message should revive conv-111, got %+v", ex.SubagentsForPane("pane-agy"))
	}
	appendLine(`{"type":"PLANNER_RESPONSE","step_index":"22","created_at":"2026-12-31T08:03:00Z","tool_calls":[{"name":"manage_subagents","args":{"Action":"\"kill_all\""}}]}`)
	if !ex.ScanTranscriptSubagents("pane-agy", "antigravity", txPath) || len(ex.SubagentsForPane("pane-agy")) != 0 {
		t.Fatalf("kill_all should clear all subagents, got %+v", ex.SubagentsForPane("pane-agy"))
	}
}

func TestSubagentClaudeTranscriptLifecycle(t *testing.T) {
	st := openTestStore(t)
	ex := NewExtractor(st)
	dir := t.TempDir()
	txPath := filepath.Join(dir, "session-1.jsonl")
	subDir := filepath.Join(dir, "session-1", "subagents")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subTx := filepath.Join(subDir, "agent-bg42.jsonl")
	if err := os.WriteFile(subTx, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	appendLine := func(line string) {
		t.Helper()
		f, err := os.OpenFile(txPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	// Foreground Agent call starts, then completes via tool_result.
	appendLine(`{"type":"assistant","timestamp":"2026-12-31T08:00:00Z","message":{"content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"description":"Read schema","subagent_type":"Explore"}}]}}`)
	if !ex.ScanTranscriptSubagents("pane-cl", "claude", txPath) {
		t.Fatal("expected foreground subagent to appear")
	}
	got := ex.SubagentsForPane("pane-cl")
	if len(got) != 1 || got[0].ID != "toolu_fg" || got[0].Name != "Read schema" {
		t.Fatalf("foreground subagent = %+v", got)
	}
	appendLine(`{"type":"user","timestamp":"2026-12-31T08:00:05Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_fg","content":"Found 3 schemas."}]}}`)
	if !ex.ScanTranscriptSubagents("pane-cl", "claude", txPath) || len(ex.SubagentsForPane("pane-cl")) != 0 {
		t.Fatalf("foreground tool_result must clear subagent, got %+v", ex.SubagentsForPane("pane-cl"))
	}

	// Background Agent call stays active across tool_result (resolving its subagents/ transcript) until task-notification completes.
	appendLine(`{"type":"assistant","timestamp":"2026-12-31T08:01:00Z","message":{"content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"description":"Run audit","run_in_background":true}}]}}`)
	appendLine(`{"type":"user","timestamp":"2026-12-31T08:01:01Z","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched successfully. agentId: bg42 running in the background."}]}}`)
	if !ex.ScanTranscriptSubagents("pane-cl", "claude", txPath) {
		t.Fatal("expected background subagent to appear")
	}
	got = ex.SubagentsForPane("pane-cl")
	if len(got) != 1 || got[0].ID != "toolu_bg" || got[0].TranscriptPath != subTx {
		t.Fatalf("background subagent = %+v, want transcript %q", got, subTx)
	}
	appendLine(`{"type":"user","timestamp":"2026-12-31T08:02:00Z","message":{"content":"<task-notification><task-id>bg42</task-id><status>completed</status></task-notification>"}}`)
	if !ex.ScanTranscriptSubagents("pane-cl", "claude", txPath) || len(ex.SubagentsForPane("pane-cl")) != 0 {
		t.Fatalf("task-notification completion must clear background subagent, got %+v", ex.SubagentsForPane("pane-cl"))
	}
}
