package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// A card of Tasks > Turns shows what the view of a turn says: by default the prompt and the
// agent's own answer, drawn as Markdown, and nothing that the summary agent wrote. Changing
// the view record changes the card, and removing the changed record gives the default back.
func TestTurnCardsShowWhatTheTurnViewSays(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 38, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	turn := rec("turn", "tr1", map[string]any{
		"taskId": "t1", "paneId": "p1", "status": "done", "captureSource": domain.FromHook,
		"prompt":   "Why is checkout slow?",
		"response": "The **tax lookup** runs twice.\n\n| Step | Time |\n|---|---|\n| tax | 900 ms |",
		"summary":  "Agent looked into performance.", "headline": "Perf review",
	})
	turn.CreatedAt, turn.UpdatedAt = at, at
	s.records["task"] = []domain.Record{rec("task", "t1", map[string]any{"title": "Checkout", "status": "in_progress", "level": 1})}
	s.records["turn"] = []domain.Record{turn}
	s.records["summary_report"] = []domain.Record{rec("summary_report", "rep1", map[string]any{
		"paneId": "p1", "sourceKind": "pane", "sourceId": "p1", "headline": "Checkout speed studied", "summary": "A report text.",
	})}
	p.Do(FocusHub(threadTab), s)
	card := func() string {
		s.version++
		return sliceColumns(screenPlain(renderScreen(p, s, 140, 38)), max(36, 140*42/100)+2, 138)
	}
	byDefault := func(step string) {
		t.Helper()
		right := card()
		for _, want := range []string{"[You] Why is checkout slow?", "The tax lookup runs twice.", "tax   900 ms"} {
			if !strings.Contains(right, want) {
				t.Errorf("%s: the card lacks %q:\n%s", step, want, right)
			}
		}
		for _, not := range []string{"Agent looked into performance", "Perf review", "Checkout speed studied", "A report text", "SUM", "**", "|"} {
			if strings.Contains(right, not) {
				t.Errorf("%s: the card shows %q:\n%s", step, not, right)
			}
		}
	}
	byDefault("the built-in view")

	s.records["view"] = []domain.Record{rec("view", "turn.card", map[string]any{"layout": map[string]any{
		"show": "stack", "parts": []any{
			map[string]any{"show": "markdown", "text": "{prompt}"},
			map[string]any{"show": "markdown", "text": "{summary}"},
		},
	}})}
	if right := card(); !strings.Contains(right, "Agent looked into performance.") || strings.Contains(right, "tax lookup") {
		t.Errorf("the changed view points at the summary, the card does not follow:\n%s", right)
	}
	delete(s.records, "view")
	byDefault("after the changed view is removed")
}
