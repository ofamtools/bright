package app

import (
	"context"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/store"
)

func TestAppSubmittedPromptAutoStarsPinsAndAttachesToProject(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	proj, _ := st.Create(ctx, "project", "proj-ui", map[string]any{"title": "UI Prompt Project"})
	rootTask, _ := st.Create(ctx, "task", "task-ui-root", map[string]any{"title": "Root Task"})
	_, _ = st.Relate(ctx, rootTask.Ref(), "in_project", proj.Ref(), nil)
	subTask, _ := st.Create(ctx, "task", "task-ui-sub", map[string]any{"title": "Subtask", "parentId": rootTask.ID})
	paneRec, _ := st.Create(ctx, "pane", "pane-ui", map[string]any{"title": "Worker", "harness": "claude", "taskId": subTask.ID})

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Dispatcher: disp})

	// Submitting a prompt via runAction("task.send_prompt") captures, stars, pins,
	// and attaches referenced artifacts to both the task and inherited project.
	err = a.runAction("task.send_prompt", map[string]any{
		"id":     subTask.ID,
		"paneId": paneRec.ID,
		"text":   "Reference https://docs.example.com/ui-prompt and internal/signals/prompt_artifacts.go",
	})
	if err != nil {
		t.Fatalf("runAction task.send_prompt: %v", err)
	}

	for _, kind := range []string{"link", "document"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil || len(recs) != 1 {
			t.Fatalf("expected 1 %s artifact, got len=%d err=%v", kind, len(recs), err)
		}
		rec := recs[0]
		if !rec.BoolProp("starred") || !rec.BoolProp("pinned") || !rec.BoolProp("fromUserPrompt") {
			t.Errorf("%s not promoted from UI prompt: %+v", rec.Ref(), rec.Props)
		}
		if rec.StringProp("captureSource") != "user_prompt" {
			t.Errorf("%s captureSource = %q, want user_prompt", rec.Ref(), rec.StringProp("captureSource"))
		}
		rels, _ := st.Related(ctx, rec.Ref(), "in_project")
		if len(rels) != 1 || rels[0].To != proj.Ref() {
			t.Errorf("%s expected in_project -> %s, got %+v", rec.Ref(), proj.Ref(), rels)
		}
		tRels, _ := st.Related(ctx, subTask.Ref(), "has_artifact")
		foundTask := false
		for _, r := range tRels {
			if r.To == rec.Ref() {
				foundTask = true
				break
			}
		}
		if !foundTask {
			t.Errorf("%s missing has_artifact edge from %s", rec.Ref(), subTask.Ref())
		}
	}
}
