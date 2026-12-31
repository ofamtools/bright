package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestNewTurnSettlesEarlierTurnsOfItsPane(t *testing.T) {
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(id, pane, status string) domain.Record {
		t.Helper()
		rec, err := st.Create(ctx, "turn", id, map[string]any{"paneId": pane, "status": status, "unread": false})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	first := add("a1", "a", "needs_input")
	add("b1", "b", "working")
	add("loose", "", "queued")
	add("a2", "a", "working")

	for id, want := range map[string]string{"a1": "answered", "a2": "working", "b1": "working", "loose": "queued"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if got := rec.StringProp("status"); got != want {
			t.Errorf("turn %s = %q, want %q", id, got, want)
		}
		if id == "a1" && (!rec.UpdatedAt.Equal(first.UpdatedAt) || rec.BoolProp("unread")) {
			t.Errorf("settling a turn counted as activity: %+v", rec)
		}
	}

	// Undo takes back the new turn, not the correction it caused.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "a2"}); err == nil {
		t.Error("undo did not remove the new turn")
	}
}
