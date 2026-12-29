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
