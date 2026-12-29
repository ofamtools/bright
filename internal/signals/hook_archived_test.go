package signals

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestALateHookLeavesAnArchivedPaneArchived(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pane, _ := st.Create(ctx, "pane", "pane-old", map[string]any{"title": "Old", "harness": "claude", "runStatus": "archived", "archived": true})
	NewExtractor(st).IngestHook(ctx, HookEvent{PaneID: pane.ID, Harness: "claude", Event: "SessionEnd", State: "done"})
	now, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: pane.ID})
	if now.StringProp("lastHookAt") == "" || now.StringProp("runStatus") != "archived" {
		t.Fatalf("after a late hook: %+v", now.Props)
	}
}
