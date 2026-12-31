package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// The card of a thread goes from its summary to all its turns and back, and enter agrees.
func TestAThreadCardFlips(t *testing.T) {
	full, _ := Specs()
	p := full.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 38, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	turn := func(id, prompt string, after time.Duration) domain.Record {
		r := rec("turn", id, map[string]any{"taskId": "t1", "paneId": "p1", "status": "done", "prompt": prompt, "response": "Answer to " + prompt})
		r.CreatedAt, r.UpdatedAt = at.Add(after), at.Add(after)
		return r
	}
	older, newer := turn("tr1", "FIRST-ASK", 0), turn("tr2", "SECOND-ASK", time.Minute)
	s.records["task"] = []domain.Record{rec("task", "t1", map[string]any{"title": "Checkout", "status": "in_progress", "level": 1})}
	s.records["turn"] = []domain.Record{newer, older}
	p.Do(FocusHub(threadTab), s)

	flip := func(label string) {
		t.Helper()
		for _, e := range p.Do(FlipCard(p.Facts(s).Focused.ID), s) {
			if st, ok := e.(page.Status); ok && strings.Contains(st.Text, label) {
				return
			}
		}
		t.Fatalf("the status does not name %q", label)
	}
	// The summary names the first turn in its digest too, so only the speaker line tells the views apart.
	shows := func(first, second bool) {
		t.Helper()
		s.version++
		text := screenPlain(renderScreen(p, s, 140, 38))
		if got := strings.Contains(text, "[You] FIRST-ASK"); got != first {
			t.Errorf("shows the first turn = %v, want %v:\n%s", got, first, text)
		}
		if got := strings.Contains(text, "[You] SECOND-ASK"); got != second {
			t.Errorf("shows the second turn = %v, want %v:\n%s", got, second, text)
		}
	}
	shows(false, true)
	flip("Turns")
	shows(true, true)
	flip("Summary")
	shows(false, true)

	flip("Turns")
	p.Do(page.Command{Name: "hub_activate"}, s) // enter closes what f opened
	shows(false, true)
	flip("Turns")
}

func TestPaneRepliedAdvancesTasksThreadCardToLatestTurn(t *testing.T) {
	full, _ := Specs()
	p := full.New().(*Page)
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 38, 140
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_thread_cards"] = true
	at := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	turn := func(id, prompt string, after time.Duration) domain.Record {
		r := rec("turn", id, map[string]any{"taskId": "t1", "paneId": "p1", "status": "done", "prompt": prompt, "response": "Answer to " + prompt})
		r.CreatedAt, r.UpdatedAt = at.Add(after), at.Add(after)
		return r
	}
	tr1 := turn("tr1", "FIRST-ASK", 0)
	tr2 := turn("tr2", "SECOND-ASK", time.Minute)
	tr3 := turn("tr3", "THIRD-ASK", 2*time.Minute)
	s.records["task"] = []domain.Record{rec("task", "t1", map[string]any{"title": "Checkout", "status": "in_progress", "level": 1})}
	s.records["turn"] = []domain.Record{tr1, tr2, tr3}
	p.Do(FocusHub(threadTab), s)

	// Page left twice to oldest turn (paneTurnIdx["p1"] == 2 -> tr1).
	p.Do(page.Column{Step: -1}, s)
	p.Do(page.Column{Step: -1}, s)
	if p.paneTurnIdx["p1"] != 2 || p.Facts(s).Focused.ID != "tr1" {
		t.Fatalf("expected offset 2 on tr1, got idx=%d focused=%s", p.paneTurnIdx["p1"], p.Facts(s).Focused.ID)
	}

	// Simulate pre-search saved offset as well so we verify turnsBefore is cleared too.
	p.turnsBefore = map[string]int{"p1": 2}

	// Add newly submitted turn tr4 and deliver PaneReplied.
	tr4 := turn("tr4", "FOURTH-ASK", 3*time.Minute)
	s.records["turn"] = append(s.records["turn"], tr4)
	s.version++
	p.Do(page.PaneReplied{PaneID: "p1", TurnID: "tr4"}, s)

	if p.paneTurnIdx["p1"] != 0 {
		t.Fatalf("expected paneTurnIdx[p1]=0 after PaneReplied, got %d", p.paneTurnIdx["p1"])
	}
	if p.turnsBefore["p1"] != 0 {
		t.Fatalf("expected turnsBefore[p1] cleared after PaneReplied, got %d", p.turnsBefore["p1"])
	}
	if got := p.Facts(s).Focused.ID; got != "tr4" {
		t.Fatalf("expected tasks thread card focused on newest turn tr4, got %s", got)
	}
	text := screenPlain(renderScreen(p, s, 140, 38))
	if !strings.Contains(text, "FOURTH-ASK") {
		t.Fatalf("expected rendered tasks thread card to show FOURTH-ASK:\n%s", text)
	}
}
