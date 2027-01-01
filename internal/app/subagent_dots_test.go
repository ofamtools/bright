package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
)

func subagentDotsOf(dots []domain.DotSpec) []domain.DotSpec {
	var out []domain.DotSpec
	for _, d := range dots {
		if d.Kind == "subagent" {
			out = append(out, d)
		}
	}
	return out
}

func (u *hubUI) inSubagentSlot(slot string) {
	u.t.Helper()
	if _, err := u.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.subagent_slot"}, "value", slot); err != nil {
		u.t.Fatal(err)
	}
}

func TestSubagentDotsHookStartStopAndParentExit(t *testing.T) {
	u := newHub(t, uiW, uiH)
	u.inSubagentSlot("strip") // the dots of the strip; subagent_line_test.go has the line
	ctx := context.Background()

	u.add("pane", "pane-parent", map[string]any{
		"title": "Claude Lead", "harness": "claude", "runStatus": "running",
	})
	u.add("turn", "turn-active", map[string]any{
		"title": "Investigate", "prompt": "Investigate", "status": "working", "paneId": "pane-parent", "harness": "claude",
	})
	u.mux.add("pane-parent", "Claude Lead", "", "running")
	u.screen()

	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-parent"))); len(got) != 0 {
		t.Fatalf("expected 0 subagent dots initially, got %+v", got)
	}

	// Hook SubagentStart -> subagent dot appears immediately on parent pane and its active turn.
	ingest := func(m map[string]any) {
		t.Helper()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		ev, err := signals.ParseHookPayload(raw)
		if err != nil {
			t.Fatal(err)
		}
		u.a.signals.IngestHook(ctx, ev)
	}

	ingest(map[string]any{
		"harness":         "claude",
		"paneId":          "pane-parent",
		"hook_event_name": "SubagentStart",
		"agent_id":        "sub-explore",
		"agent_type":      "Explore",
	})

	paneDots := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-parent")))
	if len(paneDots) != 1 || paneDots[0].Label != "Explore" || paneDots[0].Glyph != subagentDotGlyph {
		t.Fatalf("parent pane subagent dots = %+v, want 1 Explore dot", paneDots)
	}
	// Verify subagent dot color never uses pal.Focus or pal.FocusBg.
	pal := u.a.ui.cache.palette
	if col := pal.DotBlockBg(paneDots[0].Status, paneDots[0].Color); col == pal.Focus || col == pal.FocusBg {
		t.Fatalf("subagent dot color %x must never use focus color", col)
	}

	turnDots := subagentDotsOf(u.a.dotsForRecord(u.get("turn", "turn-active")))
	if len(turnDots) != 1 || turnDots[0].Label != "Explore" {
		t.Fatalf("active turn subagent dots = %+v, want 1 Explore dot", turnDots)
	}

	// Activating an in-process subagent dot without a transcript shows a clean status notice.
	if err := u.a.openDotTarget(paneDots[0].Ref); err != nil {
		t.Fatalf("openDotTarget(hook subagent): %v", err)
	}
	if !strings.Contains(u.a.ui.statusMsg, "Explore") {
		t.Fatalf("status after activating hook subagent = %q, want Explore", u.a.ui.statusMsg)
	}

	// Hook SubagentStop -> dot disappears immediately (dotCache invalidated via dotLook).
	ingest(map[string]any{
		"harness":         "claude",
		"paneId":          "pane-parent",
		"hook_event_name": "SubagentStop",
		"agent_id":        "sub-explore",
	})
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-parent"))); len(got) != 0 {
		t.Fatalf("after SubagentStop: pane subagent dots = %+v, want 0", got)
	}
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("turn", "turn-active"))); len(got) != 0 {
		t.Fatalf("after SubagentStop: turn subagent dots = %+v, want 0", got)
	}

	// Parent pane exits -> any active subagent dots disappear immediately.
	ingest(map[string]any{
		"harness":         "claude",
		"paneId":          "pane-parent",
		"hook_event_name": "SubagentStart",
		"agent_id":        "sub-2",
		"agent_type":      "Reviewer",
	})
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-parent"))); len(got) != 1 {
		t.Fatalf("expected 1 subagent before parent exit, got %+v", got)
	}
	u.mux.panes = nil
	if _, err := u.st.SetProperty(ctx, domain.Ref{Kind: "pane", ID: "pane-parent"}, "runStatus", "exited"); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-parent"))); len(got) != 0 {
		t.Fatalf("after parent pane exit: subagent dots = %+v, want 0", got)
	}
}

func TestSubagentDotsAntigravityTranscriptAppearOpenAndVanish(t *testing.T) {
	u := newHub(t, uiW, uiH)
	u.inSubagentSlot("strip") // the dots of the strip; subagent_line_test.go has the line

	u.add("pane", "pane-agy", map[string]any{
		"title": "Antigravity Orchestrator", "harness": "antigravity", "runStatus": "running",
	})
	u.mux.add("pane-agy", "Antigravity Orchestrator", "", "running")
	u.screen()

	dir := t.TempDir()
	parentTx := filepath.Join(dir, "parent-transcript.jsonl")
	childTx := filepath.Join(dir, "child-transcript.jsonl")
	if err := os.WriteFile(childTx, []byte(`{"type":"USER_INPUT","content":"Track 19"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	appendLine := func(line string) {
		t.Helper()
		f, err := os.OpenFile(parentTx, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	appendLine(`{"type":"PLANNER_RESPONSE","step_index":"1","created_at":"2026-12-31T08:00:00Z","tool_calls":[{"name":"invoke_subagent","args":{"Role":"Track 19 Worker","TypeName":"self"}}]}`)
	appendLine(`{"type":"GENERIC","step_index":"2","status":"DONE","created_at":"2026-12-31T08:00:01Z","content":"Created the following subagent:\n{\n  \"conversationId\": \"sub-agy-1\",\n  \"logAbsoluteUri\": \"file://` + childTx + `\"\n}"}`)

	if !u.a.signals.ScanTranscriptSubagents("pane-agy", "antigravity", parentTx) {
		t.Fatal("expected Antigravity transcript scan to detect active subagent")
	}

	dots := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-agy")))
	if len(dots) != 1 || dots[0].Label != "Track 19 Worker" {
		t.Fatalf("Antigravity subagent dots = %+v, want Track 19 Worker", dots)
	}

	// Opening the transcript-backed subagent dot opens its transcript in the editor/reader.
	if err := u.a.openDotTarget(dots[0].Ref); err != nil {
		t.Fatalf("openDotTarget(transcript subagent): %v", err)
	}
	if u.a.ui.currentPage() != pageEditor {
		t.Fatalf("opening transcript subagent landed on %s, want %s", u.a.ui.currentPage(), pageEditor)
	}

	// Subagent completes via SYSTEM_MESSAGE -> dot vanishes immediately.
	appendLine(`{"type":"SYSTEM_MESSAGE","step_index":"9","created_at":"2026-12-31T08:05:00Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-31T08:05:00Z sender=sub-agy-1 priority=MESSAGE_PRIORITY_HIGH content=Finished."}`)
	if !u.a.signals.ScanTranscriptSubagents("pane-agy", "antigravity", parentTx) {
		t.Fatal("expected completion scan to remove subagent")
	}
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-agy"))); len(got) != 0 {
		t.Fatalf("after Antigravity subagent completion: got %+v, want 0", got)
	}
}

func TestSubagentDotsLiveChildPaneAndOptOutSetting(t *testing.T) {
	u := newHub(t, uiW, uiH)
	u.inSubagentSlot("strip") // the dots of the strip; subagent_line_test.go has the line
	ctx := context.Background()

	u.add("pane", "pane-orch", map[string]any{
		"title": "Orchestrator", "harness": "claude", "runStatus": "running",
	})
	u.add("pane", "pane-worker", map[string]any{
		"title": "Worker Child", "harness": "codex", "runStatus": "running", "parentId": "pane-orch",
	})
	u.mux.add("pane-orch", "Orchestrator", "", "running")
	u.mux.add("pane-worker", "Worker Child", "", "running")
	u.screen()

	dots := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-orch")))
	if len(dots) != 1 || dots[0].Label != "Worker Child" || dots[0].Ref.ID != "pane:pane-worker" {
		t.Fatalf("child pane subagent dots = %+v, want Worker Child", dots)
	}

	// Opening the child-pane subagent dot opens/jumps to the child pane.
	if err := u.a.openDotTarget(dots[0].Ref); err != nil {
		t.Fatalf("openDotTarget(child pane subagent): %v", err)
	}

	// Opt-out setting ui.dot_subagents=false hides subagent dots cleanly.
	if _, err := u.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SubagentDotsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-orch"))); len(got) != 0 {
		t.Fatalf("with ui.dot_subagents=false: got %+v, want 0", got)
	}

	// Re-enabling ui.dot_subagents=true restores the live child pane dot immediately.
	if _, err := u.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SubagentDotsSetting}, "value", true); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-orch"))); len(got) != 1 {
		t.Fatalf("with ui.dot_subagents=true: got %+v, want 1", got)
	}

	// Child pane closes -> its subagent dot disappears immediately.
	u.mux.panes = u.mux.panes[:1]
	u.screen()
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-orch"))); len(got) != 0 {
		t.Fatalf("after child pane closes: got %+v, want 0", got)
	}

	// Also verify live pane exiting via Alive=false removes the dot immediately.
	u.mux.panes = append(u.mux.panes, mux.PaneInfo{
		ID: "pane-worker", Title: "Worker Child", Status: "exited", Alive: false, StartedAt: time.Now(),
	})
	u.screen()
	if got := subagentDotsOf(u.a.dotsForRecord(u.get("pane", "pane-orch"))); len(got) != 0 {
		t.Fatalf("dead child pane (Alive=false) must not produce a subagent dot, got %+v", got)
	}
}
