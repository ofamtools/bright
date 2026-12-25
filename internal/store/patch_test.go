package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"bright/internal/domain"
)

// Several processes share one database file. Each store here stands for one process.
func TestOnlyOneOfManyProcessesGetsATurn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bright.db")
	first, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	repo, err := first.Upsert(t.Context(), "repo", "repo-1", map[string]any{"title": "shop"})
	if err != nil {
		t.Fatal(err)
	}
	errTaken := errors.New("taken")
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	start := make(chan struct{})
	for i := range 8 {
		st, err := Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		wg.Go(func() {
			<-start
			who := string(rune('a' + i))
			_, err := st.PatchIf(t.Context(), repo.Ref(), map[string]any{"releasePaneId": who}, func(rec domain.Record) error {
				if rec.StringProp("releasePaneId") != "" {
					return errTaken
				}
				return nil
			})
			// An unrelated write at the same time must not undo the turn.
			if _, perr := st.Patch(t.Context(), repo.Ref(), map[string]any{"note" + who: who}); perr != nil {
				t.Error(perr)
			}
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won++
			} else if !errors.Is(err, errTaken) {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	rec, err := first.Get(t.Context(), repo.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if won != 1 || rec.StringProp("releasePaneId") == "" {
		t.Fatalf("%d of 8 got the turn, the record says %q", won, rec.StringProp("releasePaneId"))
	}
	if len(rec.Props) != 11 { // title, tags, the turn and all eight notes
		t.Fatalf("a write was lost: %v", rec.Props)
	}
}
