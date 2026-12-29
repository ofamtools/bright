package stagelog

import (
	"context"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestDispatchStageLogLifecycle(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	_, _ = st.Upsert(ctx, "pane", "p-1", map[string]any{"title": "worker-1", "runStatus": "running", "taskId": "task-1"})

	out, err := Run(ctx, st, "p-1", "coordination.stage", map[string]any{"stage": "building", "title": "Wire handlers"})
	if err != nil {
		t.Fatalf("stage building: %v", err)
	}
	if !strings.Contains(out.Message, "building") {
		t.Fatalf("unexpected message: %q", out.Message)
	}

	out, err = Run(ctx, st, "p-1", "coordination.stage", map[string]any{"stage": "gating", "title": "Running vet"})
	if err != nil {
		t.Fatalf("stage gating: %v", err)
	}
	if !strings.Contains(out.Message, "superseded 1 prior") {
		t.Fatalf("expected supersede notice: %q", out.Message)
	}

	issueOut, err := Run(ctx, st, "p-1", "coordination.log_issue", map[string]any{"title": "Vet warning", "severity": "warn"})
	if err != nil {
		t.Fatalf("log_issue: %v", err)
	}
	issueRec := issueOut.Done.(domain.Record)
	if issueRec.StringProp("stage") != "gating" || issueRec.StringProp("taskId") != "task-1" {
		t.Fatalf("issue did not inherit stage/task: %+v", issueRec.Props)
	}

	boardOut, err := Run(ctx, st, "p-1", "coordination.stages", map[string]any{})
	if err != nil {
		t.Fatalf("stages: %v", err)
	}
	board := boardOut.Data.(StageBoard)
	if board.ActiveCount != 1 || board.IssueCount != 1 {
		t.Fatalf("board counts = %+v", board)
	}
	if table := board.Table(); !strings.Contains(table, "Gating") || !strings.Contains(table, "Open Issues") || !strings.Contains(table, "Vet warning") {
		t.Fatalf("unexpected table:\n%s", table)
	}

	if _, err := Run(ctx, st, "p-1", "coordination.resolve_issue", map[string]any{"id": issueRec.ID, "note": "Cleaned up"}); err != nil {
		t.Fatalf("resolve_issue: %v", err)
	}
	after, err := Run(ctx, st, "p-1", "coordination.stages", map[string]any{})
	if err != nil {
		t.Fatalf("stages after resolve: %v", err)
	}
	if after.Data.(StageBoard).IssueCount != 0 {
		t.Fatalf("expected 0 open issues after resolve: %+v", after.Data)
	}
}
