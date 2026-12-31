package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMultiStepUndoNoPingPongAndRestoresRelations(t *testing.T) {
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Step 1: Create task + attach tag
	task, err := st.Create(ctx, "task", "task-undo-1", map[string]any{"title": "Original Title", "status": "todo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.Relate(ctx, task.Ref(), "tagged", domain.Ref{Kind: "tag", ID: "tag-urgent"}, nil); err != nil {
		t.Fatalf("relate: %v", err)
	}

	// Step 2: Update task title
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "Renamed Title"); err != nil {
		t.Fatalf("patch: %v", err)
	}

	// Step 3: Delete task
	if err := st.Delete(ctx, task.Ref()); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Inject 30 background Pomodoro countdown ticks + draft autosaves (noise!)
	for i := 0; i < 30; i++ {
		_, _ = st.Patch(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-default"}, map[string]any{"remainingSec": 1500 - i})
		_, _ = st.Upsert(ctx, "draft", "composer", map[string]any{"text": "draft"})
	}

	// Undo #1 -> must skip noise & restore the deleted task AND its tag relation!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo #1: %v", err)
	}
	restored, err := st.Get(ctx, task.Ref())
	if err != nil {
		t.Fatalf("expected deleted task restored: %v", err)
	}
	if restored.Title() != "Renamed Title" {
		t.Fatalf("expected restored title 'Renamed Title', got %q", restored.Title())
	}
	rels, _ := st.Related(ctx, task.Ref(), "tagged")
	if len(rels) != 1 || rels[0].To.ID != "tag-urgent" {
		t.Fatalf("expected tag relation restored with task, got %+v", rels)
	}

	// Undo #2 -> must NOT ping-pong back to deleted! Must step back to "Original Title"!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo #2: %v", err)
	}
	reverted, err := st.Get(ctx, task.Ref())
	if err != nil {
		t.Fatalf("expected task still present after undo #2 (no ping-pong): %v", err)
	}
	if reverted.Title() != "Original Title" {
		t.Fatalf("expected undo #2 to revert title to 'Original Title', got %q", reverted.Title())
	}

	// Undo #3 -> undoes creation of task-undo-1!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo #3: %v", err)
	}
	if _, err := st.Get(ctx, task.Ref()); err == nil {
		t.Fatalf("expected undo #3 to remove originally created task")
	}
}
