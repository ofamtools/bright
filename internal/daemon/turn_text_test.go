package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Every write keeps a copy of the whole turn, so a screen that changes all the time must
// not write one each time.
func TestARunningScreenWritesTheTurnOnlyAtItsEnds(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	for kind, props := range map[string]map[string]any{
		"pane": {"harness": "claude"},
		"turn": {"paneId": "x", "prompt": "go", "status": "working"},
	} {
		if _, err := st.Create(ctx, kind, "x", props); err != nil {
			t.Fatal(err)
		}
	}
	turn := domain.Ref{Kind: "turn", ID: "x"}
	writes := 0
	defer st.Subscribe(func(ev domain.Event) {
		if ev.Ref == turn {
			writes++
		}
	})()
	show := func(status, text string) domain.Record {
		srv.onPaneStateChange(mux.PaneInfo{ID: "x", Harness: "claude", Status: status, Alive: true}, text)
		tr, err := st.Get(ctx, turn)
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	for i := range 30 {
		show("running", fmt.Sprintf("Working on step %d of the build", i))
	}
	if tr := show("running", "more"); writes != 1 || tr.StringProp("textState") != domain.TextOpen || tr.StringProp("response") != "" {
		t.Errorf("at work: %d writes, %v", writes, tr.Props)
	}
	if tr := show("idle", "The build is ready."); tr.StringProp("response") != "The build is ready." || tr.StringProp("captureSource") != domain.FromScreen ||
		domain.TurnIsWhole(tr) || writes != 2 {
		t.Errorf("at rest: %d writes, %v", writes, tr.Props)
	}
	if show("idle", "The build is ready."); writes != 2 {
		t.Errorf("%d writes for what was there", writes)
	}
}

// A tool that only draws its screen again brings nothing new to a finished turn, so the turn is not
// looked at again for a summary. When the agent wrote more to its conversation, it is.
func TestAScreenDrawnAgainIsNoNewsOfAFinishedTurn(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	talk := filepath.Join(t.TempDir(), "talk.jsonl")
	if err := os.WriteFile(talk, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	began := time.Now().Add(-time.Hour)
	wrote := func(at time.Time) {
		t.Helper()
		if err := os.Chtimes(talk, at, at); err != nil {
			t.Fatal(err)
		}
	}
	wrote(began)
	for kind, props := range map[string]map[string]any{
		"pane": {"harness": "codex"},
		"turn": {"paneId": "x", "harness": "codex", "prompt": "go", "status": "answered", "textState": domain.TextWhole, "transcriptPath": talk, "response": "It is done.", "captureSource": domain.FromScreen},
	} {
		if _, err := st.Create(ctx, kind, "x", props); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveSummaryCall(ctx, store.SummaryCall{TurnID: "x", Result: store.SummarySame, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // the time of that look is kept in milliseconds
	looksAgain := func(screen string) bool {
		t.Helper()
		for _, status := range []string{"running", "idle"} {
			srv.onPaneStateChange(mux.PaneInfo{ID: "x", Harness: "codex", Status: status, Alive: true}, screen)
			tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "x"})
			if want := domain.TurnStatus("working", status, 0); err != nil || tr.StringProp("status") != want {
				t.Fatalf("the turn of a pane that is %s is %s: %v", status, tr.StringProp("status"), err)
			}
		}
		turns, err := st.TurnsToSummarize(ctx, began, time.Now(), 9)
		if err != nil {
			t.Fatal(err)
		}
		return len(turns) > 0
	}
	if looksAgain("It is done.") {
		t.Error("a screen that was drawn again counts as news of the turn")
	}
	if !looksAgain("It is done. And one thing more.") {
		t.Error("the answer on the screen changed, and nobody looks at the turn")
	}
	if err := st.SaveSummaryCall(ctx, store.SummaryCall{TurnID: "x", Result: store.SummarySame, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	wrote(time.Now())
	if !looksAgain("It is done. And one thing more.") {
		t.Error("the agent went on, and nobody looks at the turn")
	}
}

func TestSupersededShellOpenTurnClosesToScreen(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	if _, err := st.Create(ctx, "pane", "sh1", map[string]any{"harness": "shell"}); err != nil {
		t.Fatal(err)
	}
	first, err := st.Create(ctx, "turn", "t-open-1", map[string]any{
		"paneId": "sh1", "harness": "shell", "prompt": "echo 1", "status": "working", "textState": domain.TextOpen,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "t-open-2", map[string]any{
		"paneId": "sh1", "harness": "shell", "prompt": "echo 2", "status": "working",
	}); err != nil {
		t.Fatal(err)
	}
	srv.onPaneStateChange(mux.PaneInfo{ID: "sh1", Harness: "shell", Status: "running", Alive: true}, "$ echo 2")
	got, err := st.Get(ctx, first.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if got.StringProp("status") != "answered" || got.StringProp("textState") != domain.TextScreen {
		t.Fatalf("superseded shell turn = status:%q textState:%q, want answered/screen", got.StringProp("status"), got.StringProp("textState"))
	}
}

func TestOnlySupersededScreenTurnsAreClosed(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	for _, turn := range []struct{ id, pane, harness string }{
		{"no-pane", "", "shell"},
		{"agent", "sh1", "claude"},
		{"old", "sh1", "shell"},
		{"unknown-pane", "sh2", "shell"},
		{"running", "sh1", "shell"},
	} {
		if _, err := st.Create(ctx, "turn", turn.id, map[string]any{
			"paneId": turn.pane, "harness": turn.harness, "prompt": "go", "status": "working", "textState": domain.TextOpen,
		}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want map[string]string) {
		t.Helper()
		for _, id := range []string{"no-pane", "agent", "old", "unknown-pane", "running"} {
			got, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: id})
			if err != nil {
				t.Fatal(err)
			}
			state := domain.TextOpen
			if want[id] != "" {
				state = want[id]
			}
			if got.StringProp("textState") != state {
				t.Errorf("%s is %q, want %q", id, got.StringProp("textState"), state)
			}
		}
	}
	srv.signals.CloseSupersededOpenScreenTurns(ctx, "", "", nil) // the newest turns could not be read
	expect(nil)
	running, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "running"})
	if err != nil {
		t.Fatal(err)
	}
	newest := map[string]domain.Record{"sh1": running}
	srv.signals.CloseSupersededOpenScreenTurns(ctx, "", "", newest)
	srv.signals.CloseSupersededOpenScreenTurns(ctx, "sh1", "shell", newest)
	expect(map[string]string{"old": domain.TextScreen})
}

func TestLocalCommandSettlesWithoutPromptHook(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	tr, err := st.Create(ctx, "turn", "cmd-clear", map[string]any{
		"paneId": "p", "prompt": "/clear", "status": "working", "harness": "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	show := func(status, term string, at time.Time, want string) {
		t.Helper()
		srv.onPaneStateChange(mux.PaneInfo{ID: "p", Harness: "codex", Status: status, TermStatus: term, LastOutput: at, Alive: true}, "terminal chrome")
		got, err := st.Get(ctx, tr.Ref())
		if err != nil || got.StringProp("status") != want || got.StringProp("response") != "" {
			t.Fatalf("pane %s/%s: turn %v, err %v", status, term, got.Props, err)
		}
	}
	show("idle", "quiet", tr.CreatedAt.Add(-time.Second), "working")
	now := tr.CreatedAt.Add(time.Second)
	show("idle", "active", now, "working")
	show("idle", "quiet", now, "done")
	show("running", "active", now, "done")
}
