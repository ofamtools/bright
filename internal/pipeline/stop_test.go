package pipeline

import (
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// At an upgrade the panes live on, so a run that waits for its agent is left as it is.
func TestStopLeavesRunsAndTheirPanes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	add := func(kind, id string, props map[string]any) {
		if _, err := st.Create(t.Context(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("harness", "cat", map[string]any{"title": "Cat", "command": "cat"})
	add("pipeline", "p", map[string]any{"title": "P", "steps": []any{
		map[string]any{"id": "a", "name": "Ask", "kind": "agent", "harness": "cat", "prompt": "hello"},
		map[string]any{"id": "b", "name": "Next", "kind": "shell", "command": "echo next"},
	}})
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	eng := NewEngine(st, m, nil)
	eng.RunAsync("p")

	for end := time.Now().Add(10 * time.Second); len(m.List()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no pane was opened")
		}
	}
	if !eng.Stop(10 * time.Second) {
		t.Fatal("the run did not end")
	}
	if ids, _ := eng.Active(); len(ids) != 0 {
		t.Errorf("still busy with %v", ids)
	}
	if panes := m.List(); len(panes) != 1 || !panes[0].Alive {
		t.Errorf("the pane of the agent did not live on: %+v", panes)
	}
	runs, err := st.List(t.Context(), domain.Query{Kind: "run"})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %v, %v", runs, err)
	}
	if status := runs[0].StringProp("status"); status != "running" {
		t.Errorf("the run became %q", status)
	}
	if _, err := eng.Run(t.Context(), "p"); err == nil {
		t.Error("a run began after the stop")
	}
}
