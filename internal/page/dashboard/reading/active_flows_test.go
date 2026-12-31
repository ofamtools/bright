package reading

import (
	"iter"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

type activeFlowsSnap struct {
	paneSnapshot
	now   time.Time
	recs  []domain.Record
	runs  map[string]page.RunInfo
	steps map[string][]page.Step
}

func (s activeFlowsSnap) Now() time.Time                        { return s.now }
func (activeFlowsSnap) Search() string                          { return "" }
func (activeFlowsSnap) Version() int64                          { return 1 }
func (activeFlowsSnap) Epoch() int64                            { return 1 }
func (activeFlowsSnap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{} }
func (activeFlowsSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (activeFlowsSnap) PaneAlive(string) bool                   { return false }
func (activeFlowsSnap) TaskTree() []domain.Record               { return nil }
func (activeFlowsSnap) Style(string) (string, string)           { return "●", "cyan" }
func (activeFlowsSnap) LivePanes() iter.Seq[domain.Record] {
	return func(func(domain.Record) bool) {}
}
func (s activeFlowsSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range s.recs {
		if r.Ref() == ref {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (s activeFlowsSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.recs {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (s activeFlowsSnap) Run(rec domain.Record) page.RunInfo {
	return s.runs[rec.ID]
}
func (s activeFlowsSnap) Steps(pipe domain.Record) []page.Step {
	return s.steps[pipe.ID]
}

func TestActiveFlowsCollectsDeduplicatesEnrichesAndSorts(t *testing.T) {
	now := time.Unix(2000, 0)
	recs := []domain.Record{
		{
			Kind:  "pipeline",
			ID:    "pipe-rel",
			Props: map[string]any{"title": "Release Train"},
		},
		{
			Kind:  "pipeline",
			ID:    "pipe-ci",
			Props: map[string]any{"title": "CI Verification"},
		},
		{
			Kind:  "queue",
			ID:    "q-main",
			Props: map[string]any{"title": "Main Release Queue", "queueKind": "pipeline", "runPipelineId": "pipe-rel"},
		},
		// Active release run linked to a queue entry -> should enrich with entry branch/title & deduplicate entry.
		{
			Kind:      "run",
			ID:        "run-rel-1",
			CreatedAt: now.Add(-120 * time.Second),
			UpdatedAt: now.Add(-10 * time.Second),
			Props:     map[string]any{"title": "Run #1", "pipelineId": "pipe-rel", "status": "running"},
		},
		{
			Kind:      "queue_entry",
			ID:        "qe-linked",
			CreatedAt: now.Add(-150 * time.Second),
			UpdatedAt: now.Add(-15 * time.Second),
			Props: map[string]any{
				"title":   "Dashboard Big Digits",
				"queueId": "q-main",
				"state":   domain.EntryTaken,
				"branch":  "feat/dashboard-big-digits",
				"runId":   "run-rel-1",
			},
		},
		// Older running standalone pipeline -> should sort after newer running run.
		{
			Kind:      "run",
			ID:        "run-ci-2",
			CreatedAt: now.Add(-300 * time.Second),
			UpdatedAt: now.Add(-60 * time.Second),
			Props:     map[string]any{"title": "CI Run", "pipelineId": "pipe-ci", "status": "running", "currentStep": "Lint"},
		},
		// Paused run -> should sort after running runs, before queued entries.
		{
			Kind:      "run",
			ID:        "run-paused-3",
			CreatedAt: now.Add(-90 * time.Second),
			UpdatedAt: now.Add(-5 * time.Second),
			Props:     map[string]any{"title": "Paused Deploy", "status": "paused", "currentStep": "Confirm"},
		},
		// Standalone waiting queue_entry (no active run) -> should appear as waiting.
		{
			Kind:      "queue_entry",
			ID:        "qe-wait",
			CreatedAt: now.Add(-80 * time.Second),
			UpdatedAt: now.Add(-20 * time.Second),
			Props: map[string]any{
				"title":   "Needs Owner OK",
				"queueId": "q-main",
				"state":   domain.EntryWaitsForYou,
				"branch":  "fix/locked-file",
				"reason":  "Touches locked config",
			},
		},
		// Standalone queued queue_entry -> should sort last.
		{
			Kind:      "queue_entry",
			ID:        "qe-ready",
			CreatedAt: now.Add(-30 * time.Second),
			UpdatedAt: now.Add(-2 * time.Second),
			Props: map[string]any{
				"title":   "Next Branch",
				"queueId": "q-main",
				"state":   domain.EntryReady,
				"branch":  "feat/next",
			},
		},
		// Terminal / archived records -> must be excluded.
		{
			Kind:      "run",
			ID:        "run-done",
			CreatedAt: now.Add(-10 * time.Second),
			UpdatedAt: now.Add(-1 * time.Second),
			Props:     map[string]any{"title": "Finished", "status": "passed"},
		},
		{
			Kind:      "run",
			ID:        "run-failed",
			CreatedAt: now.Add(-10 * time.Second),
			UpdatedAt: now.Add(-1 * time.Second),
			Props:     map[string]any{"title": "Broken", "status": "failed"},
		},
		{
			Kind:      "queue_entry",
			ID:        "qe-done",
			CreatedAt: now.Add(-10 * time.Second),
			UpdatedAt: now.Add(-1 * time.Second),
			Props:     map[string]any{"title": "Shipped", "queueId": "q-main", "state": domain.EntryDone},
		},
	}

	snap := activeFlowsSnap{
		now:  now,
		recs: recs,
		runs: map[string]page.RunInfo{
			"run-rel-1": {
				Results: []page.StepResult{
					{Name: "Merge", Status: "passed"},
					{Name: "Test", Status: "passed"},
					{Name: "Build & Sign", Status: "running"},
				},
			},
		},
		steps: map[string][]page.Step{
			"pipe-rel": {{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}, {ID: "5"}},
		},
	}

	got := Read(snap, board.Query{Sizes: board.Sizes{List: 6, Helpers: 3, Tree: 40}})
	if len(got.ActiveFlows) != 5 {
		t.Fatalf("len(ActiveFlows) = %d, want 5 (deduped qe-linked, excluded terminal):\n%+v", len(got.ActiveFlows), got.ActiveFlows)
	}

	// Verify order: running (newest first), then waiting/paused (newest first), then queued.
	wantIDs := []string{"run-rel-1", "run-ci-2", "run-paused-3", "qe-wait", "qe-ready"}
	for i, wantID := range wantIDs {
		if got.ActiveFlows[i].Record.ID != wantID {
			t.Errorf("ActiveFlows[%d].ID = %q, want %q (all=%+v)", i, got.ActiveFlows[i].Record.ID, wantID, got.ActiveFlows)
		}
	}

	// Verify enrichment on run-rel-1.
	first := got.ActiveFlows[0]
	if first.Kind != "release" || first.Branch != "feat/dashboard-big-digits" || first.Step != "Build & Sign" || first.Done != 2 || first.Total != 5 {
		t.Errorf("enriched release run = %+v", first)
	}
	if first.Title != "Release Train · Dashboard Big Digits" {
		t.Errorf("enriched release title = %q, want %q", first.Title, "Release Train · Dashboard Big Digits")
	}

	// Verify standalone pipeline kind & step fallback from currentStep.
	second := got.ActiveFlows[1]
	if second.Kind != "pipeline" || second.Title != "CI Verification" || second.Step != "Lint" {
		t.Errorf("standalone pipeline run = %+v", second)
	}

	// Verify waiting queue entry carries its reason as step.
	wait := got.ActiveFlows[3]
	if wait.Kind != "release" || wait.Status != "waiting" || wait.Step != "Touches locked config" || wait.Branch != "fix/locked-file" {
		t.Errorf("waiting queue_entry = %+v", wait)
	}
}
