package store

import (
	"fmt"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// cappedStore keeps ten events at most, and has many more.
func cappedStore(t *testing.T) *Store {
	t.Helper()
	st, _ := ledgerStore(t)
	save(t, st, domain.Ref{Kind: "setting", ID: MaxEventsSetting}, map[string]any{"value": 10})
	addTasks(t, st, "new", 30)
	return st
}

func addTasks(t *testing.T, st *Store, name string, n int) {
	t.Helper()
	for i := range n {
		if _, err := st.Create(t.Context(), "task", fmt.Sprintf("%s-%d", name, i), map[string]any{"title": name}); err != nil {
			t.Fatal(err)
		}
	}
}

// cappedEvents counts those that the cap is about: what was deleted goes by age only.
const cappedEvents = `SELECT COUNT(*) FROM events WHERE kind NOT IN ('record.deleted', 'relation.deleted')`

// tidy goes on for as many passes as there is something to remove.
func tidy(t *testing.T, st *Store) (removed int64) {
	t.Helper()
	for {
		n, err := st.TidyEvents(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if removed += n; n < EventPruneBatchLimit {
			return removed
		}
	}
}

func TestTheHistoryKeepsOnlyTheNewestEvents(t *testing.T) {
	t.Parallel()
	st := cappedStore(t)
	save(t, st, domain.Ref{Kind: "setting", ID: EventPruneBatchSetting}, map[string]any{"value": 7}) // several batches in one pass
	rows, newest := number(t, st, cappedEvents), number(t, st, `SELECT MAX(seq) FROM events`)
	if n := tidy(t, st); int(n) != rows-10 {
		t.Errorf("removed %d of %d", n, rows)
	}
	if n := number(t, st, cappedEvents); n != 10 {
		t.Errorf("%d events are left", n)
	}
	if n := number(t, st, `SELECT MAX(seq) FROM events`); n != newest {
		t.Errorf("the newest is %d, was %d", n, newest)
	}
	if n := tidy(t, st); n != 0 {
		t.Errorf("a second pass removed %d", n)
	}
}

func TestTheHistoryKeepsAllEventsWhenAsked(t *testing.T) {
	t.Parallel()
	for id, value := range map[string]any{MaxEventsSetting: 0, KeepAllHistorySetting: true} {
		t.Run(id, func(t *testing.T) {
			st := cappedStore(t)
			save(t, st, domain.Ref{Kind: "setting", ID: id}, map[string]any{"value": value})
			if n := tidy(t, st); n != 0 {
				t.Errorf("removed %d", n)
			}
		})
	}
}

// The step that undo stands on can be far older than the newest events, and a batch of many.
func TestTheCapLeavesTheWholeStepThatUndoStandsOn(t *testing.T) {
	t.Parallel()
	st := cappedStore(t)
	refs := []domain.Ref{{Kind: "task", ID: "new-1"}, {Kind: "task", ID: "new-2"}, {Kind: "task", ID: "new-3"}}
	if _, err := st.ArchiveBatch(ByUser(t.Context()), refs); err != nil {
		t.Fatal(err)
	}
	const current = `SELECT u.event_seq FROM undo_state s JOIN undo_nodes u ON u.id=s.current_node_id WHERE s.id=1`
	at := number(t, st, current)
	for i := range 20 { // what Mabuchii does by itself is no step of undo
		if _, err := st.Create(Automatic(t.Context()), "task", fmt.Sprintf("auto-%d", i), map[string]any{"title": "auto"}); err != nil {
			t.Fatal(err)
		}
	}
	if now := number(t, st, current); now != at {
		t.Fatalf("undo moved from %d to %d", at, now)
	}
	tidy(t, st)
	if n := number(t, st, cappedEvents); n != 10+len(refs) {
		t.Errorf("%d events are left", n)
	}
	if _, err := st.Undo(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if rec, err := st.Get(t.Context(), ref); err != nil || rec.BoolProp("archived") {
			t.Errorf("%s did not come back: %v", ref, err)
		}
	}
}

// Mabuchii asks the history what the owner removed, so that it does not bring it back.
func TestTheCapLeavesWhatWasDeletedUntilItIsTooOld(t *testing.T) {
	t.Parallel()
	st := cappedStore(t)
	gone, from, to := domain.Ref{Kind: "task", ID: "new-1"}, domain.Ref{Kind: "task", ID: "new-2"}, domain.Ref{Kind: "task", ID: "new-3"}
	if err := st.Delete(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(t.Context(), from, "related", to, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.Unrelate(t.Context(), from, "related", to); err != nil {
		t.Fatal(err)
	}
	addTasks(t, st, "later", 30)
	remembers := func(want bool) {
		t.Helper()
		deleted, err := st.WasDeleted(t.Context(), gone)
		if err != nil {
			t.Fatal(err)
		}
		unlinked, err := st.WasUnlinked(t.Context(), from, to)
		if err != nil {
			t.Fatal(err)
		}
		if deleted != want || unlinked != want {
			t.Errorf("deleted %v, unlinked %v, want %v", deleted, unlinked, want)
		}
	}
	tidy(t, st)
	remembers(true)
	if n := number(t, st, cappedEvents); n != 10 {
		t.Errorf("%d other events are left", n)
	}
	if _, err := st.TidyEvents(t.Context(), time.Now().AddDate(0, 0, defaultEventRetentionDays+1)); err != nil {
		t.Fatal(err)
	}
	remembers(false)
}
