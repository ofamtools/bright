package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ageHistory makes the entries of a record this old, each one second after the one before. After
// the entries in pauses, ten minutes pass.
func ageHistory(t *testing.T, st *Store, ref domain.Ref, start time.Time, pauses ...int64) {
	t.Helper()
	entries, err := st.entriesAfter(t.Context(), ref, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, err := st.db.Exec(`UPDATE events SET ts=? WHERE seq=?`, start.UTC().Format(time.RFC3339Nano), e.seq); err != nil {
			t.Fatal(err)
		}
		if start = start.Add(time.Second); slices.Contains(pauses, e.seq) {
			start = start.Add(10 * time.Minute)
		}
	}
}

func TestOnlyOldStepsLeaveTheHistory(t *testing.T) {
	st, _ := ledgerStore(t)
	now := time.Now()
	screen := func(n int) string { return fmt.Sprintf("Reading the files\nLooking at the tests\nWorking %d", n) }
	turn, late, note := domain.Ref{Kind: "turn", ID: "turn-1"}, domain.Ref{Kind: "turn", ID: "turn-2"}, domain.Ref{Kind: "note", ID: "note-1"}
	last := func() (seq int64) {
		if err := st.db.QueryRow(`SELECT MAX(seq) FROM events`).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	for i := range 5 {
		save(t, st, note, map[string]any{"title": "Note", "body": screen(i)})
	}
	if _, err := st.db.Exec(`UPDATE events SET ts=?`, now.AddDate(0, 0, -6).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	var stay []int64
	write := func(keep bool, props map[string]any) int64 {
		save(t, st, turn, props)
		if keep {
			stay = append(stay, last())
		}
		return last()
	}
	write(true, map[string]any{"title": "One", "response": screen(0)})
	write(false, map[string]any{"response": screen(1)})
	write(true, map[string]any{"response": screen(2), "tags": []string{"mine"}}) // something else changed too
	write(false, map[string]any{"response": screen(3)})
	lasted := write(true, map[string]any{"response": screen(4)}) // nothing new for ten minutes
	write(true, map[string]any{"response": screen(5)})           // the next one is another text
	write(true, map[string]any{"response": "My own words"})
	write(false, map[string]any{"response": screen(6)})
	write(true, map[string]any{"title": "Two"})
	write(true, map[string]any{"response": screen(7)}) // the last one
	ageHistory(t, st, turn, now.AddDate(0, 0, -5), lasted)
	for i := range 5 {
		save(t, st, late, map[string]any{"response": screen(i)})
	}
	ageHistory(t, st, late, now.AddDate(0, 0, -3))
	others := number(t, st, `SELECT COUNT(*) FROM events WHERE ref_id<>'turn-1'`)

	rule, err := st.StepRule(t.Context())
	if err != nil || rule.Off() != "" || rule.Of() != "turn.response" || rule.Days() != 4 {
		t.Fatalf("rule %+v, %v", rule, err)
	}
	before := number(t, st, `SELECT COUNT(*) FROM events`)
	look, err := st.LookForSteps(t.Context(), rule, now)
	if err != nil || look.Entries != 3 || number(t, st, `SELECT COUNT(*) FROM events`) != before {
		t.Fatalf("looking found %d entries, %v", look.Entries, err)
	}
	no := errors.New("no")
	if _, err := st.RemoveSteps(t.Context(), rule, now, func(context.Context) error { return no }); !errors.Is(err, no) || number(t, st, `SELECT COUNT(*) FROM events`) != before {
		t.Fatalf("it went on without permission: %v", err)
	}
	gone, err := st.RemoveSteps(t.Context(), rule, now, func(context.Context) error { return nil })
	if err != nil || gone.Entries != look.Entries || gone.Bytes != look.Bytes {
		t.Fatalf("removed %d of %d, %v", gone.Entries, look.Entries, err)
	}
	entries, err := st.entriesAfter(t.Context(), turn, 0)
	if err != nil {
		t.Fatal(err)
	}
	var left []int64
	for _, e := range entries {
		left = append(left, e.seq)
	}
	if !slices.Equal(left, stay) {
		t.Errorf("left %v, want %v", left, stay)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events WHERE ref_id<>'turn-1'`); n != others {
		t.Errorf("%d other entries left of %d", n, others)
	}
	if again, err := st.RemoveSteps(t.Context(), rule, now, func(context.Context) error { return nil }); err != nil || again.Entries != 0 {
		t.Errorf("a second run removed %d, %v", again.Entries, err)
	}
	// The history of the record still reads, and undo still takes back the last change.
	if sets, err := st.RecordHistory(t.Context(), turn, 50); err != nil || len(sets) != len(stay) {
		t.Errorf("history shows %d changes, want %d, %v", len(sets), len(stay), err)
	}
	if _, err := st.UndoChangeSet(t.Context(), turn, stay[len(stay)-1]); err != nil {
		t.Fatal(err)
	}
	if rec, err := st.Get(t.Context(), turn); err != nil || rec.StringProp("response") != screen(6) || rec.Title() != "Two" {
		t.Errorf("undo gave %v, %v", rec.Props, err)
	}
}

func TestTheRuleForStepsCanBeTurnedOff(t *testing.T) {
	st, _ := ledgerStore(t)
	for id, value := range map[string]any{domain.HistoryStepsSetting: false, KeepAllHistorySetting: true, domain.HistoryStepDaysSetting: 0} {
		setting := domain.Ref{Kind: "setting", ID: id}
		was, err := st.Get(t.Context(), setting)
		if err != nil {
			t.Fatal(err)
		}
		save(t, st, setting, map[string]any{"value": value})
		if rule, err := st.StepRule(t.Context()); err != nil || rule.Off() == "" {
			t.Errorf("%s = %v does not stop it, %v", id, value, err)
		}
		save(t, st, setting, map[string]any{"value": was.Props["value"]})
	}
}

// Nobody knows how long a text stood when the clock was set back after it, so it stays.
func TestATextBeforeTheClockWentBackStays(t *testing.T) {
	st, _ := ledgerStore(t)
	turn, now := domain.Ref{Kind: "turn", ID: "turn-1"}, time.Now()
	for i := range 4 {
		save(t, st, turn, map[string]any{"response": fmt.Sprintf("Reading\nLooking\nWorking %d", i)})
	}
	entries, err := st.entriesAfter(t.Context(), turn, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE events SET ts=?`, now.AddDate(0, 0, -6).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries[2:] {
		if _, err := st.db.Exec(`UPDATE events SET ts=? WHERE seq=?`, now.AddDate(0, 0, -6).Add(-time.Hour).UTC().Format(time.RFC3339Nano), e.seq); err != nil {
			t.Fatal(err)
		}
	}
	rule, err := st.StepRule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if found, err := st.LookForSteps(t.Context(), rule, now); err != nil || found.Entries != 1 { // only the one after it
		t.Errorf("%d entries go, want 1, %v", found.Entries, err)
	}
}

func TestTheNameOfTheRuleHoldsTheWay(t *testing.T) {
	rule := StepRule{days: 4, props: map[string][]string{"turn": {"response"}}}
	if rule.Name() != rule.name(stepWay) || rule.name(stepWay) == rule.name(stepWay+1) {
		t.Errorf("a new way would keep the old yes: %q", rule.Name())
	}
}
