package dispatch_test

import (
	"context"
	"errors"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestReplyThatIsNotDeliveredFails(t *testing.T) {
	for name, alive := range map[string]bool{"send": true, "spawn": false} {
		t.Run(name, func(t *testing.T) {
			f := newPromptFixture(t, false)
			ctx := context.Background()
			f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: "p1", Alive: alive})
			f.mux.sendErr, f.mux.spawnErr = errors.New("no"), errors.New("no")
			turn, err := f.st.Create(ctx, "turn", "", map[string]any{"paneId": "p1", "status": "answered"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.disp.Execute(ctx, "turn.reply", map[string]any{"id": turn.ID, "text": "hi"}); err == nil {
				t.Error("a reply that no agent got must fail")
			}
			if turns, _ := f.st.List(ctx, domain.Query{Kind: "turn"}); len(turns) != 1 {
				t.Errorf("it must not be recorded as sent: %d turns", len(turns))
			}
		})
	}
}
