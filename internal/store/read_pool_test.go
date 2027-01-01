package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// soon fails when something waits for a reading that only ends after it.
func soon(t *testing.T, what string, do func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s waits for the open reading", what)
	}
}

func TestAnOpenReadingStopsNobodyAndStaysAsItWas(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "b.db"))
	ctx := t.Context()
	task, err := st.Create(ctx, "task", "", map[string]any{"title": "Before"})
	if err != nil {
		t.Fatal(err)
	}
	db, done, err := st.beginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	soon(t, "a write", func() error {
		_, err := st.SetProperty(ctx, task.Ref(), "title", "After")
		return err
	})
	soon(t, "another reading", func() error {
		rec, err := st.Get(ctx, task.Ref())
		if err == nil && rec.Title() != "After" {
			t.Errorf("a new reading has %q", rec.Title())
		}
		return err
	})
	if rec, err := db.get(ctx, task.Ref()); err != nil || rec.Title() != "Before" {
		t.Errorf("the open reading has %q now (%v)", rec.Title(), err)
	}

	closed := make(chan error, 1)
	go func() { closed <- st.Close() }()
	select {
	case <-closed:
		t.Error("Close did not wait for the open reading")
	case <-time.After(50 * time.Millisecond):
	}
	done()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, task.Ref()); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// Each write of a record saves its epoch with it, so both have to be the same in each reading.
func TestTheEpochOfAReadingBelongsToItsData(t *testing.T) {
	t.Parallel()
	for _, path := range []string{filepath.Join(t.TempDir(), "b.db"), ":memory:"} {
		st := openStore(t, path)
		ctx := t.Context()
		task, err := st.Create(ctx, "task", "", map[string]any{"title": "0"})
		if err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		var readers sync.WaitGroup
		for range 2 * defaultReadConnections {
			readers.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					var epoch int64
					db, done, err := st.beginReadAt(ctx, func(at int64) { epoch = at })
					if err != nil {
						t.Error(err)
						return
					}
					rec, err := db.get(ctx, task.Ref())
					done()
					if err != nil || rec.Epoch != epoch {
						t.Errorf("%s: a reading at epoch %d has the record of epoch %d (%v)", path, epoch, rec.Epoch, err)
						return
					}
				}
			})
		}
		for i := range 200 {
			if _, err := st.SetProperty(ctx, task.Ref(), "title", domain.FormatValue(i+1)); err != nil {
				t.Error(err)
				break
			}
		}
		close(stop)
		readers.Wait()
	}
}

func TestTheSettingSaysHowManyReadAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	st := openStore(t, path)
	ctx := t.Context()
	size := func(s *Store) int { return s.readers.db.Stats().MaxOpenConnections }
	if got := size(st); got != defaultReadConnections {
		t.Errorf("without the setting: %d", got)
	}
	for _, c := range []struct{ value, want int }{{2, 2}, {0, 1}, {3, 3}} {
		if _, err := st.Upsert(ctx, "setting", ReadConnectionsSetting, map[string]any{"value": c.value}); err != nil {
			t.Fatal(err)
		}
		if got := size(st); got != c.want {
			t.Errorf("the setting says %d: %d", c.value, got)
		}
	}
	if got := size(openStore(t, path)); got != 3 {
		t.Errorf("a store that opens later: %d", got)
	}
	if openStore(t, ":memory:").readers != nil {
		t.Error("a database in memory has a pool, whose connections would each see an empty one")
	}
}
