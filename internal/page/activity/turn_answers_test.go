package activity

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func (f fakeSnap) Epoch() int64                     { return int64(len(f.records)) }
func (f fakeSnap) Schemas() []domain.NounSchema     { return nil }
func (f fakeSnap) RecentLines(string, int) []string { return nil }

// The line of a turn in Activity says what the turn's view says (turn.line): by default
// the start of its answer, not its summary.
func TestTurnLineShowsWhatTheTurnViewSays(t *testing.T) {
	turn := domain.Record{Kind: "turn", ID: "tr1", Props: map[string]any{
		"prompt": "Why is checkout slow?", "response": "The tax lookup runs twice.", "summary": "Agent looked into performance.",
	}}
	s := sampleSnapshot()
	if got := entrySummary(turn, s); !strings.Contains(got, "The tax lookup runs twice.") || strings.Contains(got, "Agent looked") {
		t.Errorf("line of a turn = %q", got)
	}
	s.records = append(s.records, domain.Record{Kind: "view", ID: "turn.line", Props: map[string]any{"layout": map[string]any{
		"show": "stack", "parts": []any{map[string]any{"name": "says", "show": "text", "value": "summary"}},
	}}})
	if got := entrySummary(turn, s); !strings.Contains(got, "Agent looked into performance.") {
		t.Errorf("the changed view points at the summary, line of a turn = %q", got)
	}
}

// The row of a report is titled by the newest turn it is about, as that turn's view says it
// (turn.title): the prompt, then the start of the answer. Not by the report's summary. A
// report about no turn keeps its own title.
func TestReportRowIsTitledByItsTurn(t *testing.T) {
	s := sampleSnapshot()
	s.records = append(s.records,
		domain.Record{Kind: "turn", ID: "tr-old", CreatedAt: s.now.Add(-2 * time.Hour), Props: map[string]any{"paneId": "px", "prompt": "An older prompt", "response": "Older."}},
		domain.Record{Kind: "turn", ID: "tr-new", CreatedAt: s.now.Add(-time.Hour), Props: map[string]any{"paneId": "px", "prompt": "Why is checkout slow?", "response": "The tax lookup runs twice.", "summary": "Agent looked into performance."}},
	)
	about := domain.Record{Kind: "summary_report", ID: "rep-x", Props: map[string]any{"paneId": "px", "headline": "Perf review", "summary": "A report text."}}
	alone := domain.Record{Kind: "summary_report", ID: "rep-y", Props: map[string]any{"headline": "Weekly digest"}}
	p := &Page{}
	if got := p.titleOf(about, s); got != "Why is checkout slow? — The tax lookup runs twice." {
		t.Errorf("row of a report about a pane = %q", got)
	}
	// A search finds the report by what its row shows, and still by its own text.
	s.records = append(s.records, about, alone)
	for _, query := range []string{"tax lookup", "perf review"} {
		found := collectTitled(s, catAll, query, func(rec domain.Record) string { return p.titleOf(rec, s) })
		ids := map[string]bool{}
		for _, e := range found.entries {
			ids[e.rec.ID] = true
		}
		if !ids["rep-x"] || ids["rep-y"] {
			t.Errorf("search %q found %v, want the report rep-x and not rep-y", query, ids)
		}
	}
	if got := p.titleOf(alone, s); got != alone.Title() {
		t.Errorf("row of a report about no turn = %q, want its own title %q", got, alone.Title())
	}
}

// The page names the views that draw the row with the focus and the detail beside it.
func TestActivityNamesTheViewsOfARow(t *testing.T) {
	s := sampleSnapshot()
	s.records = append(s.records, domain.Record{Kind: "turn", ID: "tr1", Props: map[string]any{"paneId": "px"}})
	wide, narrow := &Page{lastW: 200, lastH: 50}, &Page{lastW: 60, lastH: 50}
	for _, c := range []struct {
		p           *Page
		rec         domain.Record
		row, detail string
	}{
		{wide, domain.Record{Kind: "turn", ID: "tr1"}, "turn.line", "turn.open"},
		{narrow, domain.Record{Kind: "turn", ID: "tr1"}, "turn.line", ""},
		{wide, domain.Record{Kind: "summary_report", ID: "rep-x", Props: map[string]any{"paneId": "px"}}, "turn.title", ""},
		{wide, domain.Record{Kind: "summary_report", ID: "rep-y"}, "", ""},
		{wide, domain.Record{Kind: "run", ID: "run-1"}, "", ""},
	} {
		if row, detail := c.p.viewsOf(c.rec, s); row != c.row || detail != c.detail {
			t.Errorf("%s is drawn by %q and %q, want %q and %q", c.rec.Ref(), row, detail, c.row, c.detail)
		}
	}
}
