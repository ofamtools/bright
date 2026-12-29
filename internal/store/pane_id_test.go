package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestPaneIDUsed(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pane-stored", "pane-archived", "pane-deleted"} {
		if _, err := st.Create(ctx, "pane", id, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Archive(ctx, domain.Ref{Kind: "pane", ID: "pane-archived"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, domain.Ref{Kind: "pane", ID: "pane-deleted"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "", map[string]any{"paneId": "pane-turn"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{
		"pane-stored": true, "pane-archived": true, "pane-deleted": true, "pane-turn": true, "pane-free": false,
	} {
		if used, err := st.paneIDUsed(ctx, id); err != nil || used != want {
			t.Errorf("paneIDUsed(%s) = %v, %v; want %v", id, used, err, want)
		}
	}
}
