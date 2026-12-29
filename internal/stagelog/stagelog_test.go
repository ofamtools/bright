package stagelog

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openSeeded(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return st
}

func TestSingleActiveStageAutoSupersedes(t *testing.T) {
	ctx := context.Background()
	st := openSeeded(t)
	t1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t2.Add(5 * time.Minute)

	first, err := Enter(ctx, st, EnterInput{Stage: "building", Title: "Coding parser", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: t1})
	if err != nil {
		t.Fatalf("enter building: %v", err)
	}
	if first.State != StateActive || len(first.Superseded) != 0 {
		t.Fatalf("first = %+v", first)
	}

	second, err := Enter(ctx, st, EnterInput{Stage: "testing", Title: "Running checks", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: t2})
	if err != nil {
		t.Fatalf("enter testing: %v", err)
	}
	if second.State != StateActive || len(second.Superseded) != 1 || second.Superseded[0] != first.Log.ID {
		t.Fatalf("second = %+v, want superseded [%s]", second, first.Log.ID)
	}
	oldRec, err := st.Get(ctx, first.Log.Ref())
	if err != nil {
		t.Fatalf("get superseded: %v", err)
	}
	if oldRec.StringProp("state") != StateSuperseded || oldRec.StringProp("supersededBy") != second.Log.ID || oldRec.StringProp("endedAt") == "" {
		t.Fatalf("superseded record not updated: %+v", oldRec.Props)
	}

	// Logging an issue inherits current active stage ("testing") and does NOT supersede it.
	issue, err := LogIssue(ctx, st, IssueInput{Title: "Flaky lock test", Severity: "error", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: t2.Add(time.Minute)})
	if err != nil {
		t.Fatalf("log issue: %v", err)
	}
	if issue.StringProp("stage") != "testing" || issue.StringProp("state") != StateOpen {
		t.Fatalf("issue props = %+v", issue.Props)
	}
	curStage, _, ok := CurrentStage(ctx, st, "p-1", "l-1")
	if !ok || curStage != "testing" {
		t.Fatalf("current stage after issue = %q (ok=%v), want testing", curStage, ok)
	}

	// Entering idle closes active stage and leaves no active stage.
	idle, err := Enter(ctx, st, EnterInput{Stage: "idle", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: t3})
	if err != nil {
		t.Fatalf("enter idle: %v", err)
	}
	if idle.State != StateDone || len(idle.Superseded) != 1 || idle.Superseded[0] != second.Log.ID {
		t.Fatalf("idle = %+v", idle)
	}
	if stage, _, ok := CurrentStage(ctx, st, "p-1", "l-1"); ok {
		t.Fatalf("expected no active stage after idle, got %q", stage)
	}

	// Resolving the issue marks it resolved and records the note.
	resolved, err := ResolveIssue(ctx, st, issue.ID, "Fixed mutex ordering", t3.Add(time.Minute))
	if err != nil {
		t.Fatalf("resolve issue: %v", err)
	}
	if resolved.StringProp("state") != StateResolved || !strings.Contains(resolved.StringProp("body"), "Fixed mutex ordering") {
		t.Fatalf("resolved = %+v", resolved.Props)
	}
}

func TestApplyToBoardRespectsOptOutSetting(t *testing.T) {
	ctx := context.Background()
	st := openSeeded(t)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	_, _ = st.Upsert(ctx, "pane", "p-1", map[string]any{"title": "claude", "runStatus": "running"})
	_, err := Enter(ctx, st, EnterInput{Stage: "testing", Title: "Unit suite", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	_, err = LogIssue(ctx, st, IssueInput{Title: "Ratchet overflow", Severity: "blocker", PaneID: "p-1", LaneID: "l-1", Repo: "bright", Now: now})
	if err != nil {
		t.Fatal(err)
	}

	idx, err := LoadIndex(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	repo := domain.Record{Kind: "repo", ID: "r-1", Props: map[string]any{"title": "bright"}}
	items := []domain.WorkItem{{Group: domain.WorkNow, LaneID: "l-1", Title: "Stage logs", PaneID: "p-1", Pane: "claude", PaneOpen: true}}
	out := idx.ApplyToBoard(items, BoardContext{Repo: repo, Repos: []domain.Record{repo}, LaneRepo: func(string) string { return "r-1" }})
	if len(out) != 2 || out[0].Group != domain.WorkStage("testing") || out[1].Group != domain.WorkIssues {
		t.Fatalf("ApplyToBoard = %+v", out)
	}

	// Opt-out via ui.coordination_stages = false restores flat board.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingCoordinationStages}, "value", false); err != nil {
		t.Fatal(err)
	}
	off, err := LoadIndex(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	flat := off.ApplyToBoard(items, BoardContext{Repo: repo, Repos: []domain.Record{repo}})
	if len(flat) != 1 || flat[0].Group != domain.WorkNow {
		t.Fatalf("opt-out board = %+v", flat)
	}
}

func TestOptOutSettingAsText(t *testing.T) {
	st := openSeeded(t)
	for value, want := range map[string]bool{"false": false, "true": true} {
		// "bright record set" stores the value as text.
		if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: SettingCoordinationStages}, "value", value); err != nil {
			t.Fatal(err)
		}
		if got := StagesEnabled(t.Context(), st); got != want {
			t.Errorf("StagesEnabled with %q = %v, want %v", value, got, want)
		}
	}
}

func TestCloseActiveKeepsStagesOfOtherLanes(t *testing.T) {
	st := openSeeded(t)
	for id, at := range map[string][2]string{
		"mine": {"p-1", "l-1"}, "helper": {"p-2", "l-1"}, "no-lane": {"p-1", ""}, "other-lane": {"p-1", "l-2"}, "other-pane": {"p-2", ""},
	} {
		if _, err := st.Upsert(t.Context(), Kind, id, map[string]any{"title": id, "logKind": LogKindStage, "stage": "testing", "state": StateActive, "paneId": at[0], "laneId": at[1]}); err != nil {
			t.Fatal(err)
		}
	}
	closed, err := CloseActive(t.Context(), st, "p-1", "l-1", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(closed)
	if want := []string{"helper", "mine", "no-lane"}; !slices.Equal(closed, want) {
		t.Fatalf("closed %v, want %v", closed, want)
	}
}
