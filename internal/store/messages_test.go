package store

import (
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOkayHoldsForOnePane(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// The okays as they were before they had a pane.
	if _, err := st.execMessage(t.Context(), `ALTER TABLE message_okays DROP COLUMN pane_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.execMessage(t.Context(), `INSERT INTO message_okays(message_id, text, approved_at) VALUES('old','hi','')`); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, id := range []string{"old", "new"} {
		if _, err := st.Create(t.Context(), "message", id, map[string]any{"text": "hi", "paneId": "p1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.OkayMessage(t.Context(), "new", MessageOkay{Text: "hi", PaneID: "p1"}); err != nil {
		t.Fatal(err)
	}
	claim := func(id, pane string, want bool) {
		t.Helper()
		if got, err := st.ClaimMessage(t.Context(), id, "hi", pane); err != nil || got != want {
			t.Fatalf("claim %s for %s: %v, %v", id, pane, got, err)
		}
	}
	claim("old", "p2", false)
	claim("old", "p1", true)
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "message", ID: "new"}, "paneId", "p2"); err != nil {
		t.Fatal(err)
	}
	claim("new", "p1", false) // the message is for another pane now
	claim("new", "p2", false) // and that one has no okay
}

func TestMessagesSentAlmostAtOnceKeepTheirOrder(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// The first time has zeros at the end, which are not stored.
	for id, at := range map[string]string{"one": "2026-12-26T01:00:00.28Z", "two": "2026-12-26T01:00:00.2801Z"} {
		if _, err := st.Create(t.Context(), "message", id, map[string]any{"state": "waiting"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.execMessage(t.Context(), `UPDATE records SET created_at=? WHERE id=?`, at, id); err != nil {
			t.Fatal(err)
		}
	}
	open, err := st.OpenMessages(t.Context())
	if err != nil || len(open) != 2 || open[0].ID != "one" {
		t.Fatalf("the order is %v, %v", open, err)
	}
}
