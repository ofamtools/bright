package panesum

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestFreshReusesPaneAndTurnSummaries(t *testing.T) {
	now := time.Now().UTC()
	pane := domain.Record{
		Kind:      "pane",
		ID:        "pane-1",
		UpdatedAt: now.Add(-20 * time.Minute),
		Props: map[string]any{
			"summary":      "Implemented nightly archive",
			"summarizedAt": now.Add(-10 * time.Minute).Format(time.RFC3339Nano),
		},
	}
	oldTurn := domain.Record{
		Kind:      "turn",
		ID:        "turn-1",
		CreatedAt: now.Add(-30 * time.Minute),
		UpdatedAt: now.Add(-15 * time.Minute),
		Props:     map[string]any{"paneId": "pane-1"},
	}

	got, fresh := Fresh(pane, []domain.Record{oldTurn}, nil)
	if !fresh || got != "Implemented nightly archive" {
		t.Fatalf("expected fresh pane summary reuse, got (%q, %v)", got, fresh)
	}

	newerUnsummarized := domain.Record{
		Kind:      "turn",
		ID:        "turn-2",
		CreatedAt: now.Add(-5 * time.Minute),
		UpdatedAt: now.Add(-5 * time.Minute),
		Props:     map[string]any{"paneId": "pane-1"},
	}
	if _, fresh := Fresh(pane, []domain.Record{oldTurn, newerUnsummarized}, nil); fresh {
		t.Fatalf("expected stale summary when newer turn lacks summary")
	}

	oldTurn.Props["summary"] = "Finished step 1"
	newerUnsummarized.Props["summary"] = "Finished step 2"
	composed, fresh := Fresh(pane, []domain.Record{oldTurn, newerUnsummarized}, nil)
	if !fresh || composed != "- Finished step 1\n- Finished step 2" {
		t.Fatalf("expected composed turn summaries, got (%q, %v)", composed, fresh)
	}
}
