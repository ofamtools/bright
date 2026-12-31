package agents

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func (w world) Schemas() []domain.NounSchema { return nil }

// The noise free view of a pane shows a turn's answer, and for a turn without one what the
// turn's view says (turn.answer: "no answer yet"); it does not fall back to the summary.
func TestNoiseFreeShowsTheAnswerNotTheSummary(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	turn := func(id, answer string, ago time.Duration) domain.Record {
		return domain.Record{Kind: "turn", ID: id, CreatedAt: now.Add(-ago), Props: map[string]any{
			"paneId": "p0", "prompt": "Prompt of " + id, "response": answer, "summary": "Summary text of " + id,
		}}
	}
	s := nfWorld{
		world: world{layout: "focus"}, now: now, flags: map[string]bool{},
		panes: []page.Pane{{Record: domain.Record{Kind: "pane", ID: "p0", Props: map[string]any{"title": "Builder", "runStatus": "running"}}, Task: "t1"}},
		turns: []domain.Record{turn("one", "The tax lookup runs twice.", time.Minute), turn("two", "", 0)},
	}
	p := Spec().New()
	p.Do(page.Command{Name: "toggle_noise_free"}, s)
	sc, _ := draw(p, s, 120, 36)
	text := screenText(sc)
	if !strings.Contains(text, "The tax lookup runs twice.") || !strings.Contains(text, "no answer yet") || strings.Contains(text, "Summary text of") {
		t.Errorf("noise free view:\n%s", text)
	}
}

func TestPaneRepliedResetsNoiseFreeScrollToLatestTurn(t *testing.T) {
	p := Spec().New().(*Page)
	p.noiseFreeScroll = map[string]int{"p0": 14, "p1": 7}
	p.Do(page.PaneReplied{PaneID: "p0", TurnID: "tr-new"}, nfWorld{})
	if p.noiseFreeScroll["p0"] != 0 {
		t.Fatalf("expected p0 noise-free scroll reset to 0, got %d", p.noiseFreeScroll["p0"])
	}
	if p.noiseFreeScroll["p1"] != 7 {
		t.Fatalf("expected unrelated p1 noise-free scroll preserved at 7, got %d", p.noiseFreeScroll["p1"])
	}
}
