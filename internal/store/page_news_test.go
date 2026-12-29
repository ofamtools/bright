package store

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestLookingAtAPageLeavesNoTrace(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	made, err := st.Create(ByAgent(t.Context()), "page", "audit", map[string]any{"title": "Audit"})
	if err != nil {
		t.Fatal(err)
	}
	if domain.PageSign(made) != domain.PageNew {
		t.Fatalf("a page of an agent has no sign: %v", made.Props)
	}
	rows := func() int { return number(t, st, `SELECT COUNT(*) FROM events`) }
	before := rows()
	if err := st.NoteOnPage(t.Context(), "audit", domain.PageSeen(time.Now())); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Get(t.Context(), made.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if rec.BoolProp("unread") || rec.StringProp("seenAt") == "" || !rec.UpdatedAt.Equal(made.UpdatedAt) {
		t.Errorf("after the look: %v, updated %v", rec.Props, rec.UpdatedAt)
	}
	if now := rows(); now != before {
		t.Errorf("looking wrote %d history rows", now-before)
	}
}
