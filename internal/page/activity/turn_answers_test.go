package activity

import (
	"strings"
	"testing"

	"bright/internal/domain"
)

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
