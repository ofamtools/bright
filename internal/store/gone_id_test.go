package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// TestAGoneIDIsNoOtherRecord looks up IDs that are not there next to records that look like them.
func TestAGoneIDIsNoOtherRecord(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, r := range [][3]string{
		{"pane", "pane-6a156a78", "echo pane-cee5aaa9 one"},
		{"pane", "pane-7b156a78", "echo pane-cee5aaa9 two"},
		{"pane", "pane-8c156a78", "pane-list of the shop"},
		{"pane", "pane-9d156a78", "pane-deadbeef"},
		{"turn", "turn-005c97a6", "Look at turn-1b2c3d4e again"},
		{"queue_entry", "entry-10ce8a853e18b3fd-1", "After entry-20ce8a853e18b3fd-1"},
		{"decision", "deci-01c075c5", "Instead of ques-0a0b0c0d"},
	} {
		if _, err := st.Create(ctx, r[0], r[1], map[string]any{"title": r[2]}); err != nil {
			t.Fatal(err)
		}
	}
	// The only entry is archived, and still shows what the IDs of its kind look like.
	if _, err := st.Create(ctx, "queue_entry", "socks", map[string]any{"title": "Also entry-20ce8a853e18b3fd-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Archive(ctx, domain.Ref{Kind: "queue_entry", ID: "entry-10ce8a853e18b3fd-1"}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, kind, query, want string }{
		{"several similar ones", "pane", "pane-cee5aaa9", ""},
		{"written with its kind", "pane", "pane:pane-cee5aaa9", ""},
		{"one similar one", "turn", "turn-1b2c3d4e", ""},
		{"a longer hash", "queue_entry", "entry-20ce8a853e18b3fd-1", ""},
		{"a question that is no decision either", "question", "ques-0a0b0c0d", ""},
		{"a label that is this text", "pane", "pane-deadbeef", "pane-9d156a78"},
		{"a word that begins like an ID", "pane", "pane-list", "pane-8c156a78"},
		{"a short beginning", "turn", "turn-005c", "turn-005c97a6"},
		{"a long beginning", "queue_entry", "entry-10ce8a85", "entry-10ce8a853e18b3fd-1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, err := st.ResolveRef(ctx, c.kind, c.query)
			if rec.ID != c.want {
				t.Fatalf("%q is %q (%v), want %q", c.query, rec.ID, err, c.want)
			}
			id := strings.TrimPrefix(c.query, c.kind+":")
			if c.want == "" && (!errors.Is(err, store.ErrNotFound) || !strings.HasSuffix(err.Error(), "there is no "+c.kind+" with the ID "+id)) {
				t.Fatalf("it says %v", err)
			}
		})
	}
}
