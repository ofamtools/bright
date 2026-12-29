package callerpane

import (
	"context"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestWhatIsMadeAfterTheEndIsNotKept(t *testing.T) {
	ctx, s := In(context.Background(), "pane-1")
	note := func() {
		Note(ctx, domain.NounSchema{}, domain.Record{Kind: "document", ID: "d", Props: map[string]any{"paneId": "pane-1"}})
	}
	note()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(note)
	}
	made := s.Close()
	for _, rec := range made {
		_ = rec.Title()
	}
	wg.Wait()
	note()
	if len(made) < 1 || len(s.Close()) != 0 {
		t.Errorf("%d records at the end, and later ones were kept", len(made))
	}
}

func TestWithoutHidesThePane(t *testing.T) {
	if pane, known := Of(context.Background()); pane != "" || known {
		t.Errorf("a plain context has the pane %q, known %v", pane, known)
	}
	ctx, _ := In(context.Background(), "pane-1")
	ctx = Without(ctx)
	if pane, known := Of(ctx); pane != "" || !known {
		t.Errorf("after Without the pane is %q, known %v", pane, known)
	}
	props := map[string]any{}
	Stamp(ctx, domain.NounSchema{}, "document", props)
	Note(ctx, domain.NounSchema{}, domain.Record{Kind: "document", Props: map[string]any{"paneId": "pane-1"}})
	if len(props) != 0 {
		t.Errorf("it was stamped: %v", props)
	}
}
