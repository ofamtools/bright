package focus

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func (d data) Epoch() int64                            { return 1 }
func (d data) Schemas() []domain.NounSchema            { return nil }
func (d data) RecentLines(string, int) []string        { return nil }
func (d data) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }

// The modal of a turn, and of a report about a turn, shows the prompt and the agent's
// answer as the turn's view says it (turn.open), not the summary.
func TestPreviewOfATurnShowsWhatTheTurnViewSays(t *testing.T) {
	turn := domain.Record{Kind: "turn", ID: "tr1", Props: map[string]any{
		"prompt": "Why is checkout slow?", "response": "The **tax lookup** runs twice.", "summary": "Agent looked into performance.", "status": "running",
	}}
	report := domain.Record{Kind: "summary_report", ID: "rep1", Props: map[string]any{"sourceKind": "turn", "sourceId": "tr1", "summary": "A report text.", "headline": "Perf review"}}
	s := data{records: []domain.Record{turn, report}}
	for _, shown := range []domain.Record{turn, report} {
		got := strings.Join(body(shown, 80, s), "\n")
		if !strings.Contains(got, "[You] Why is checkout slow?") || !strings.Contains(got, "The tax lookup runs twice.") || strings.Contains(got, "Agent looked") || strings.Contains(got, "A report text") {
			t.Errorf("modal of %s:\n%s", shown.Kind, got)
		}
		if title := heading(shown, s); title != "Why is checkout slow?" {
			t.Errorf("title of %s = %q, want the prompt", shown.Kind, title)
		}
	}
	turn.Props["response"] = ""
	if got := strings.Join(body(turn, 80, s), "\n"); !strings.Contains(got, "no answer yet") || strings.Contains(got, "Agent looked") {
		t.Errorf("modal of a turn without an answer:\n%s", got)
	}
}

// The page names the view that draws the row with the focus, and the modal its own.
func TestFocusNamesTheViewOfARow(t *testing.T) {
	turn := domain.Record{Kind: "turn", ID: "tr1", Props: map[string]any{"prompt": "Why?"}}
	about := domain.Record{Kind: "summary_report", ID: "rep1", Props: map[string]any{"sourceKind": "turn", "sourceId": "tr1"}}
	alone := domain.Record{Kind: "summary_report", ID: "rep2", Props: map[string]any{"headline": "Weekly digest"}}
	for _, c := range []struct {
		rec        domain.Record
		row, modal string
	}{{about, "turn.title", "turn.open"}, {alone, "", ""}} {
		s := data{records: []domain.Record{turn, c.rec}}
		full, preview := Specs()
		if row, modal := full.New().Facts(s).View, preview.New().Facts(s).View; row != c.row || modal != c.modal {
			t.Errorf("%s: row drawn by %q and modal by %q, want %q and %q", c.rec.ID, row, modal, c.row, c.modal)
		}
	}
}
