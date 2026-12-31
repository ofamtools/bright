package stagelog

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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

func TestInferContextPrefersRecordsToEnvironment(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"pane", "p-me", map[string]any{"title": "me", "taskId": "t-me", "projectId": "pr-me"}},
		{"pane", "p-bare", map[string]any{"title": "bare"}},
		{"lane", "l-worker", map[string]any{"title": "worker", "laneStatus": "running", "taskId": "t-worker", "projectId": "pr-worker"}},
		{"lane", "l-bare", map[string]any{"title": "bare", "laneStatus": "running"}},
	} {
		if _, err := st.Upsert(t.Context(), r.kind, r.id, r.props); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MABUCHII_PANE_ID", "p-outside")
	t.Setenv("MABUCHII_TASK_ID", "t-env")
	t.Setenv("MABUCHII_PROJECT_ID", "pr-env")
	for _, tc := range []struct {
		name, caller string
		args         map[string]any
		want         [4]string // pane, lane, task, project
	}{
		{"own pane", "p-me", nil, [4]string{"p-me", "", "t-me", "pr-me"}},
		{"own pane that knows nothing", "p-bare", nil, [4]string{"p-bare", "", "t-env", "pr-env"}},
		{"pane of another store", "", nil, [4]string{"", "", "t-env", "pr-env"}},
		{"another pane", "p-me", map[string]any{"paneId": "p-bare"}, [4]string{"p-bare", "", "", ""}},
		{"another lane", "p-me", map[string]any{"laneId": "l-worker"}, [4]string{"p-me", "l-worker", "t-worker", "pr-worker"}},
		{"another lane that knows nothing", "p-me", map[string]any{"laneId": "l-bare"}, [4]string{"p-me", "l-bare", "", ""}},
		{"said outright", "p-me", map[string]any{"taskId": "t-x", "projectId": "pr-x"}, [4]string{"p-me", "", "t-x", "pr-x"}},
	} {
		c := inferContext(t.Context(), st, tc.caller, tc.args)
		if got := [4]string{c.paneID, c.laneID, c.taskID, c.projectID}; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
