package domain

import (
	"strings"
	"testing"
)

func TestDuckStatusAcrossHeterogeneousNouns(t *testing.T) {
	cases := []struct {
		name       string
		rec        Record
		wantOK     bool
		wantProp   string
		wantNorm   string
		wantActive bool
	}{
		{
			name:       "pane runStatus",
			rec:        Record{Kind: "pane", ID: "pane-1", Props: map[string]any{"runStatus": "running"}},
			wantOK:     true,
			wantProp:   "runStatus",
			wantNorm:   "running",
			wantActive: true,
		},
		{
			name:       "pane exited",
			rec:        Record{Kind: "pane", ID: "pane-2", Props: map[string]any{"runStatus": "exited"}},
			wantOK:     true,
			wantProp:   "runStatus",
			wantNorm:   "exited",
			wantActive: false,
		},
		{
			name:       "lane laneStatus",
			rec:        Record{Kind: "lane", ID: "lane-1", Props: map[string]any{"laneStatus": "review"}},
			wantOK:     true,
			wantProp:   "laneStatus",
			wantNorm:   "review",
			wantActive: true,
		},
		{
			name:       "task status",
			rec:        Record{Kind: "task", ID: "task-1", Props: map[string]any{"status": "in_progress"}},
			wantOK:     true,
			wantProp:   "status",
			wantNorm:   "in_progress",
			wantActive: true,
		},
		{
			name:       "queue_entry state",
			rec:        Record{Kind: "queue_entry", ID: "qe-1", Props: map[string]any{"state": "waits_for_you"}},
			wantOK:     true,
			wantProp:   "state",
			wantNorm:   "waits_for_you",
			wantActive: true,
		},
		{
			name:       "pr reviewDecision fallback",
			rec:        Record{Kind: "pr", ID: "pr-1", Props: map[string]any{"reviewDecision": "APPROVED"}},
			wantOK:     true,
			wantProp:   "reviewDecision",
			wantNorm:   "approved",
			wantActive: true,
		},
		{
			name:       "page reviewStatus",
			rec:        Record{Kind: "page", ID: "page-1", Props: map[string]any{"reviewStatus": "unreviewed"}},
			wantOK:     true,
			wantProp:   "reviewStatus",
			wantNorm:   "unreviewed",
			wantActive: true,
		},
		{
			name:       "schedule lastStatus",
			rec:        Record{Kind: "schedule", ID: "sched-1", Props: map[string]any{"lastStatus": "passed"}},
			wantOK:     true,
			wantProp:   "lastStatus",
			wantNorm:   "passed",
			wantActive: false,
		},
		{
			name:       "custom user noun with status duck-types automatically",
			rec:        Record{Kind: "deployment", ID: "dep-1", Props: map[string]any{"status": "canary_rolling"}},
			wantOK:     true,
			wantProp:   "status",
			wantNorm:   "canary_rolling",
			wantActive: true,
		},
		{
			name:   "record with no status properties",
			rec:    Record{Kind: "tag", ID: "tag-1", Props: map[string]any{"title": "Urgent"}},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, ok := tc.rec.DuckStatus()
			if ok != tc.wantOK {
				t.Fatalf("DuckStatus() ok = %v, want %v (st=%+v)", ok, tc.wantOK, st)
			}
			if !tc.wantOK {
				return
			}
			if st.Prop != tc.wantProp {
				t.Errorf("Prop = %q, want %q", st.Prop, tc.wantProp)
			}
			if st.Normalized != tc.wantNorm {
				t.Errorf("Normalized = %q, want %q", st.Normalized, tc.wantNorm)
			}
			if st.Active != tc.wantActive {
				t.Errorf("Active = %v, want %v", st.Active, tc.wantActive)
			}
			if st.Glyph == "" || st.Color == "" || st.Badge() == "" {
				t.Errorf("incomplete RecordStatus: %+v", st)
			}
			if strings.EqualFold(st.Color, "focus") || strings.EqualFold(st.Color, "focusbg") {
				t.Errorf("RecordStatus illegally used Focus color token: %q", st.Color)
			}
		})
	}
}

func TestDuckStatusPaneRankOrder(t *testing.T) {
	needsInput := DuckStatusFromValue("runStatus", "needs_input")
	running := DuckStatusFromValue("runStatus", "running")
	idle := DuckStatusFromValue("runStatus", "idle")
	exited := DuckStatusFromValue("runStatus", "exited")

	if !(needsInput.Rank < running.Rank && running.Rank < idle.Rank && idle.Rank < exited.Rank) {
		t.Fatalf("pane status ranks out of order: needs_input=%d running=%d idle=%d exited=%d",
			needsInput.Rank, running.Rank, idle.Rank, exited.Rank)
	}
	if !needsInput.Active || !running.Active || !idle.Active || exited.Active {
		t.Fatalf("pane active flags wrong: needs_input=%v running=%v idle=%v exited=%v",
			needsInput.Active, running.Active, idle.Active, exited.Active)
	}
}

func TestDuckStatusSpecificityAndHasStatusProp(t *testing.T) {
	rec := Record{
		Kind: "pane",
		ID:   "pane-9",
		Props: map[string]any{
			"runStatus": "needs_input",
			"status":    "exited",
		},
	}
	st, ok := rec.DuckStatus()
	if !ok || st.Prop != "runStatus" || st.Normalized != "needs_input" {
		t.Fatalf("runStatus must take precedence over status, got %+v ok=%v", st, ok)
	}
	if !HasStatusProp([]string{"title", "laneStatus"}) {
		t.Fatal("expected HasStatusProp true for laneStatus")
	}
	if HasStatusProp([]string{"title", "path", "description"}) {
		t.Fatal("expected HasStatusProp false for non-status props")
	}
}
