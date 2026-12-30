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

// When the newest turn has no final response yet, closed and expanded thread cards show the
// last response received from the agent instead of the small pane snapshot (@tail), unless
// ui.card_pane_snapshot is explicitly enabled.
func TestTurnCardsPreferLastAgentResponseOverPaneSnapshot(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 38, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	s.flags[domain.ThreadCardSummarySetting] = false
	s.tails = map[string][]string{"p1": {"RAW TERMINAL SNAPSHOT LINE"}}

	t1 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	earlier := rec("turn", "tr1", map[string]any{
		"taskId": "t1", "paneId": "p1", "status": "done", "captureSource": domain.FromTranscript,
		"prompt":   "First question",
		"response": "Last agent reply from earlier turn.",
	})
	earlier.CreatedAt, earlier.UpdatedAt = t1, t1
	working := rec("turn", "tr2", map[string]any{
		"taskId": "t1", "paneId": "p1", "status": "working",
		"prompt": "Follow-up while working",
	})
	working.CreatedAt, working.UpdatedAt = t2, t2

	s.records["task"] = []domain.Record{rec("task", "t1", map[string]any{"title": "Checkout", "status": "in_progress", "level": 1})}
	s.records["turn"] = []domain.Record{earlier, working}
	p.Do(FocusHub(threadTab), s)

	renderRight := func() string {
		s.version++
		return sliceColumns(screenPlain(renderScreen(p, s, 140, 38)), max(36, 140*42/100)+2, 138)
	}
	closed := renderRight()
	if !strings.Contains(closed, "Last agent reply from earlier turn.") {
		t.Errorf("closed card should show last agent response:\n%s", closed)
	}
	if strings.Contains(closed, "RAW TERMINAL SNAPSHOT LINE") {
		t.Errorf("closed card should not show pane snapshot by default:\n%s", closed)
	}

	// Expand the card: still shows the agent response, never the raw pane snapshot.
	p.(*Page).expanded[working.Ref()] = true
	expanded := renderRight()
	if !strings.Contains(expanded, "Last agent reply from earlier turn.") || strings.Contains(expanded, "RAW TERMINAL SNAPSHOT LINE") {
		t.Errorf("expanded card should prefer last agent response over pane snapshot:\n%s", expanded)
	}

	// With no prior agent responses, opt-in ui.card_pane_snapshot restores @tail.
	s.records["turn"] = []domain.Record{working}
	s.flags[domain.CardPaneSnapshotSetting] = true
	withSnap := renderRight()
	if !strings.Contains(withSnap, "RAW TERMINAL SNAPSHOT LINE") {
		t.Errorf("opt-in ui.card_pane_snapshot should show pane snapshot when no response exists:\n%s", withSnap)
	}
}
