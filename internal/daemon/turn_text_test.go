package daemon

import (
	"context"
	"fmt"
	"testing"

	"bright/internal/domain"
	"bright/internal/mux"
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
