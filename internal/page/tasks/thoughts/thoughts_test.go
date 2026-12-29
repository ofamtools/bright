package thoughts

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func TestBuildPreservesNotesOverflowAndRendersCommentsThoughtsAndAssoc(t *testing.T) {
	task := domain.Record{
		Kind: "task",
		ID:   "t1",
		Props: map[string]any{
			"title": "Ship awareness",
			"notes": "l1\nl2\nl3\nl4\nl5\nl6\nl7",
		},
	}
	var g [4][]domain.Record
	g[0] = []domain.Record{{Kind: "lane", ID: "l1", Props: map[string]any{"title": "Lane 1"}}}
	g[1] = []domain.Record{
		{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Pane 1"}},
		{Kind: "pane", ID: "p2", Props: map[string]any{"title": "Pane 2"}},
	}
	g[2] = []domain.Record{
		{Kind: "comment", ID: "c1", Props: map[string]any{"author": "alice", "body": "Read comment", "unread": false}},
		{Kind: "comment", ID: "c2", Props: map[string]any{"author": "bob", "body": "Unread comment", "unread": true}},
		{Kind: "context", ID: "ctx1", Props: map[string]any{"title": "API Spec", "summary": "Key endpoint details"}},
		{Kind: "document", ID: "d1", Props: map[string]any{"title": "Design Doc"}},
		{Kind: "decision", ID: "dec1", Props: map[string]any{"title": "Pick protocol", "status": "open"}},
	}
	g[3] = []domain.Record{{Kind: "turn", ID: "tr1"}, {Kind: "turn", ID: "tr2"}}

	lines := Build(task, g, 80, 6, func(s string, _ int) []string { return strings.Split(s, "\n") })
	if len(lines) < 9 {
		t.Fatalf("expected notes + comments + thoughts + summary lines, got %d: %+v", len(lines), lines)
	}
	if lines[5].Kind != KindNoteOverflow || !strings.Contains(lines[5].Text, "more note lines") {
		t.Fatalf("line 5 = %+v, want KindNoteOverflow with 'more note lines'", lines[5])
	}
	if lines[6].Kind != KindCommentUnread || !strings.Contains(lines[6].Text, "Unread comment") {
		t.Fatalf("unread comment should render before read comment, got %+v", lines[6])
	}
	last := lines[len(lines)-1]
	if last.Kind != KindSummary {
		t.Fatalf("last line = %+v, want KindSummary", last)
	}
	for _, want := range []string{"▸2 panes", "⟳1 lane", "▤1 doc", "?1 decision", "≡2 turns"} {
		if !strings.Contains(last.Text, want) {
			t.Errorf("summary strip %q missing %q", last.Text, want)
		}
	}

	pal := render.DefaultPalette()
	for _, ln := range lines {
		rail, _, textCol, _, _ := LineStyle(ln, pal)
		if rail == pal.Focus || rail == pal.FocusBg || textCol == pal.Focus || textCol == pal.FocusBg {
			t.Errorf("LineStyle leaked Focus color on %+v", ln)
		}
	}
}
