package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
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
