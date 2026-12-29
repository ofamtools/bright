package dispatch_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAgentEventUpdatesTheNewestTurn(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	for _, id := range []string{"turn-old", "turn-new"} {
		if _, err := st.Create(ctx, "turn", id, map[string]any{"paneId": "pane-x1", "status": "working"}); err != nil {
			t.Fatal(err)
		}
	}
	// Starring the old turn makes it the most recently updated one.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "turn", ID: "turn-old"}, "starred", true); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "agent.event", map[string]any{"pane": "pane-x1", "state": "idle", "summary": "ok"}); err != nil {
		t.Fatal(err)
	}
	if got := prop(t, st, "turn", "turn-new", "status"); got != "done" {
		t.Errorf("newest turn = %q, want done", got)
	}
	if got := prop(t, st, "turn", "turn-old", "response"); got != "" {
		t.Errorf("the event wrote its summary to the old turn: %q", got)
	}
}
