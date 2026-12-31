package topics

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorAboutForEmptyAndMultiBadgeGroup(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Empty topics list -> About card instead of blank Inspector.
	emptySnap := snap{now: now}
	pEmpty := Spec().New().(*Page)
	pEmpty.Do(page.Settle{W: 120, H: 30}, emptySnap)
	if f := pEmpty.Facts(emptySnap); f.HasFocused || f.About == nil || f.About.Title != "Topics" {
		t.Fatalf("empty topics Facts = HasFocused:%v About:%+v", f.HasFocused, f.About)
	}

	// Topic with multiple linked panes -> focusing badge group exposes About card.
	s := snap{
		now: now,
		records: []domain.Record{
			{Kind: "topic", ID: "top-1", Props: map[string]any{"title": "Inspector"}},
			{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "Worker A"}},
			{Kind: "pane", ID: "pane-2", Props: map[string]any{"title": "Worker B"}},
			{Kind: "turn", ID: "turn-1", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{"paneId": "pane-1", "prompt": "One"}},
			{Kind: "turn", ID: "turn-2", CreatedAt: now.Add(-1 * time.Minute), Props: map[string]any{"paneId": "pane-2", "prompt": "Two"}},
		},
		rels: []domain.Relation{
			{From: domain.Ref{Kind: "turn", ID: "turn-1"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-1"}},
			{From: domain.Ref{Kind: "turn", ID: "turn-2"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-1"}},
		},
	}
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 120, H: 30}, s)
	p.Do(page.Click{Kind: "badge", ID: "pane"}, s)
	fb := p.Facts(s)
	if fb.HasFocused {
		t.Fatalf("multi-record badge should expose About card, got Focused=%+v", fb.Focused)
	}
	if fb.About == nil || fb.About.Title != "2 panes" || fb.About.Line != "Linked to Inspector" {
		t.Fatalf("badge group About = %+v", fb.About)
	}
}
