package cli

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoRetentionCommands(t *testing.T) {
	h := newCLI(t)
	ctx := context.Background()
	if _, err := h.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "store.undo_max_nodes"}, "value", 0); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"First", "Second"} {
		if _, err := h.st.Create(ctx, "task", "", map[string]any{"title": title}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		tree, err := h.st.UndoTree(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(tree.Nodes)
	}
	before := count()
	for _, bad := range []string{"0", "-1", "1.5", "2abc"} {
		if _, err := h.run("undo", "prune", "--keep", bad); err == nil {
			t.Fatalf("accepted keep %q", bad)
		}
	}
	if _, err := h.run("undo", "prune"); err != nil {
		t.Fatal(err)
	}
	if got := count(); before < 2 || got != before {
		t.Fatalf("unlimited prune left %d of %d steps", got, before)
	}
	if _, err := h.run("undo", "prune", "--keep", "1"); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 1 {
		t.Fatalf("prune left %d steps", got)
	}
	if _, err := h.run("mcp", "call", "undo.clear", "{}"); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 0 {
		t.Fatalf("clear left %d steps", got)
	}
}
