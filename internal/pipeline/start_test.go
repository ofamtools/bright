package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestAskingTwiceStartsOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(id string, step map[string]any) {
		step["id"], step["name"] = "s", "S"
		if _, err := st.Create(t.Context(), "pipeline", id, map[string]any{"title": id, "useWorktree": false, "steps": []any{step}}); err != nil {
			t.Fatal(err)
		}
	}
	add("child", map[string]any{"kind": "shell", "command": "echo x >> count"})
	add("parent", map[string]any{"kind": "record", "action": "start"})
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "pipeline", ID: "child"}, map[string]any{"cwd": t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	var e *Engine
	e = NewEngine(st, nil, func(ctx context.Context, _ string, _ map[string]any) (any, error) {
		return e.Start(ctx, RunRequest{PipelineID: "child", RunID: "inside", StartedByRunID: "not-this-one"})
	})

	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			run, err := e.Start(t.Context(), RunRequest{PipelineID: "child", RunID: "once"})
			if err != nil || run.ID != "once" || run.StringProp("status") != "passed" {
				t.Errorf("%v, %v", run, err)
			}
		})
	}
	all.Wait()
	if runs, _ := st.List(t.Context(), domain.Query{Kind: "run"}); len(runs) != 1 {
		t.Errorf("%d runs", len(runs))
	}

	// The run whose step starts another one is known, and one that has ended does not count.
	parent, err := e.Start(t.Context(), RunRequest{PipelineID: "parent", StartedByRunID: "once"})
	if err != nil || parent.StringProp("status") != "passed" {
		t.Fatalf("%v, %v", parent, err)
	}
	if by := parent.StringProp("startedByRunId"); by != "" {
		t.Errorf("a run that a person started says %q", by)
	}
	inside, _ := st.Get(t.Context(), domain.Ref{Kind: "run", ID: "inside"})
	if by := inside.StringProp("startedByRunId"); by != parent.ID {
		t.Errorf("it was started by %q, not %q", by, parent.ID)
	}

	for id, want := range map[string]string{"once": "of the pipeline child", "../x": "cannot have the ID"} {
		if _, err := e.Start(t.Context(), RunRequest{PipelineID: "parent", RunID: id}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", id, err)
		}
	}
}
