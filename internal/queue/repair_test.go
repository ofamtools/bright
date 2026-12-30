package queue

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestRepairsAreCountedFromTheFirstRelease(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Create(ctx, "queue", "q", map[string]any{"title": "Out"}); err != nil {
		t.Fatal(err)
	}
	in := func(e Entry, of, root string, attempt int) domain.Record {
		t.Helper()
		e.QueueID = "q"
		rec, err := Add(ctx, st, e)
		if err != nil {
			t.Fatal(err)
		}
		if rec.StringProp("repairOf") != of || rec.StringProp("repairRoot") != root || rec.IntProp("repairAttempt") != attempt {
			t.Errorf("%s repairs %q from %q, attempt %d; want %q, %q, %d", rec.Title(), rec.StringProp("repairOf"),
				rec.StringProp("repairRoot"), rec.IntProp("repairAttempt"), of, root, attempt)
		}
		return rec
	}
	out := func(rec domain.Record, tag string) {
		t.Helper()
		if _, err := st.Patch(ctx, rec.Ref(), map[string]any{"state": domain.EntryDone, "releaseTag": tag}); err != nil {
			t.Fatal(err)
		}
	}
	in(Entry{Branch: "new", Title: "New", Text: "It says why it repairs v1.0.0 in a sentence"}, "", "", 0)
	out(in(Entry{Branch: "a", Title: "Mend (repairs v1.0.0)"}, "v1.0.0", "v1.0.0", 1), "v1.0.1")
	out(in(Entry{Branch: "b", Title: "Mend it", Handoff: "What was done\n\nRepairs v1.0.1"}, "v1.0.1", "v1.0.0", 2), "v1.0.2")
	third := in(Entry{Branch: "c", Title: "Again", RepairOf: "v1.0.2", RepairAttempt: 1}, "v1.0.2", "v1.0.0", 3)

	// Given back and handed in again it is still the same attempt, also when nobody says so.
	if err := GiveBack(ctx, st, third.ID, "no"); err != nil {
		t.Fatal(err)
	}
	in(Entry{Branch: "c", Title: "Again"}, "v1.0.2", "v1.0.0", 3)
}
