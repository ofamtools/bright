package feed

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/composer"
)

func (f fakeSnap) Schemas() []domain.NounSchema { return nil }

// A Feed card and the first view of its modal show what the views of a turn say: by
// default the answer, without one the pane's last lines, then "no answer yet"; never the
// summary. A changed view record changes the card.
func TestFeedCardsShowWhatTheTurnViewSays(t *testing.T) {
	turn := domain.Record{Kind: "turn", ID: "tr1", Props: map[string]any{
		"prompt": "Why is checkout slow?", "response": "The tax lookup runs twice.", "summary": "Agent looked into performance.", "status": "done",
	}}
	s := fakeSnap{records: map[string][]domain.Record{}, recent: map[string][]string{"p1": {"reading tax.go"}}}
	text := func(tr domain.Record) string {
		prompt, answer := cardPreviewLines(tr, 60, s)
		return strings.Join(prompt, " ") + " / " + strings.Join(answer, " ") + " // " + strings.Join(exchangeLines(tr, 60, s), " ")
	}
	if got := text(turn); !strings.HasPrefix(got, "Why is checkout slow? / The tax lookup runs twice. //") || strings.Count(got, "The tax lookup runs twice.") != 2 || strings.Contains(got, "Agent looked") {
		t.Errorf("with an answer: %q", got)
	}
	turn.Props["response"] = ""
	if got := text(turn); !strings.Contains(got, "/ no answer yet //") || strings.Contains(got, "Agent looked") {
		t.Errorf("without an answer: %q", got)
	}
	turn.Props["paneId"] = "p1"
	if got := text(turn); strings.Count(got, "reading tax.go") != 2 {
		t.Errorf("without an answer, with a pane: %q", got)
	}
	s.records["view"] = []domain.Record{{Kind: "view", ID: "turn.feed", Props: map[string]any{"layout": map[string]any{
		"show": "stack", "parts": []any{map[string]any{"name": "answer", "show": "markdown", "text": "{summary}"}},
	}}}}
	if got := text(turn); !strings.HasPrefix(got, " / Agent looked into performance. //") {
		t.Errorf("the changed view points at the summary: %q", got)
	}
}

// The page names the view that says what the card with the focus shows, so that g E opens it.
func TestFeedNamesTheViewOfACard(t *testing.T) {
	s := fakeSnap{records: map[string][]domain.Record{"turn": {{Kind: "turn", ID: "tr1", Props: map[string]any{"prompt": "Why?", "paneId": "p1"}}}}}
	full, modal := Specs(composer.New())
	p, m := full.New().(*Page), modal.New()
	if got := p.Facts(s).View; got != "turn.feed" {
		t.Errorf("a card is drawn by %q, want turn.feed", got)
	}
	if got := m.Facts(s).View; got != "turn.open" {
		t.Errorf("the modal is drawn by %q, want turn.open", got)
	}
	m.Do(CycleView(), s)
	p.cycleKeyView(cardViewKey(s.records["turn"][0]))
	if card, open := p.Facts(s).View, m.Facts(s).View; card != "" || open != "" {
		t.Errorf("a conversation is drawn by %q and %q, want no view", card, open)
	}
}
