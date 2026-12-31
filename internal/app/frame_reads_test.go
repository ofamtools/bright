package app

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// A frame draws what the window has in memory: it asks no table, and waits for no answer of the
// daemon. This holds on every page that is registered, so a new one is in here by itself, and on the
// page where each kind of record is at home, from the first frame there. The write before a frame has
// put its record into the memory, no matter which program wrote it.
func TestFramesReadNoTables(t *testing.T) {
	source := filepath.Join(t.TempDir(), "demo.db")
	seeded, err := store.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.SeedDefaults(t.Context(), seeded), store.SeedDemo(t.Context(), seeded), seeded.Close()); err != nil {
		t.Fatal(err)
	}
	// Without an event loop the frame does what else a worker does, so its tables count too, and it
	// has to ask the daemon by itself.
	t.Run("without panes", func(t *testing.T) { framesReadNothing(t, source, false) })
	t.Run("in a window with busy panes", func(t *testing.T) { framesReadNothing(t, source, true) })
}

func framesReadNothing(t *testing.T, source string, window bool) {
	ctx := t.Context()
	st := frameStore(t, source)
	other, err := store.Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	client, calls := frameClient(t, window)
	cat := catalog.NewDefault()
	a := New(Options{Store: st, Catalog: cat, Mux: client, Pipeline: client, Dispatcher: dispatch.New(st, cat, client, client)})
	a.projecting = window
	a.SetSize(200, 56)
	var waits atomic.Int64
	frameWaits.Store(&waits)
	t.Cleanup(func() { frameWaits.Store(nil) })

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	outside := func(err error) { // a write by another program, and the look for it
		t.Helper()
		_, looked := st.CheckOutside(ctx)
		must(errors.Join(err, looked))
	}
	outside(nil) // starts the watch
	note, err := st.Create(ctx, "note", "", map[string]any{"title": "Probe"})
	must(err)
	n, _ := countFrameCalls(calls, func() { _, _ = st.Get(ctx, note.Ref()); _, _ = client.Status() })
	if n == 0 || waits.Load() == 0 {
		t.Fatalf("the counters do not count: %d reads, %d questions", n, waits.Load())
	}

	type step struct {
		name string
		do   func()
	}
	look := func(where string, steps ...step) {
		t.Helper()
		for _, s := range steps {
			s.do()
			waits.Store(0)
			reads, _ := countFrameCalls(calls, func() { a.renderFrame(io.Discard, nil) })
			if reads != 0 {
				t.Errorf("%s, %s: a frame asked the database %d times; read through store.Window", where, s.name, reads)
			}
			if asked := waits.Load(); window && asked != 0 {
				t.Errorf("%s, %s: a frame waited for the daemon %d times; show the last answer and ask in the background", where, s.name, asked)
			}
		}
	}
	nothing := func() {}
	writes := 0
	value := func() int { writes++; return writes }

	for _, id := range append(slices.Sorted(maps.Keys(a.hosted.pages)), pagePrototypes) { // the one that the shell draws
		look(string(id),
			step{"opened", func() { a.refreshCacheIfNeeded(); a.ui.standOn(id) }},
			step{"again", nothing},
			step{"after a key", func() { a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'}) }},
			step{"after a write", func() { _, err := st.SetProperty(ctx, note.Ref(), "title", fmt.Sprint("Probe ", value())); must(err) }},
			step{"after a relation", func() {
				_, err := st.Relate(ctx, note.Ref(), "references", domain.Ref{Kind: "page", ID: string(id)}, nil)
				must(err)
			}},
			step{"after a write to a side table", func() { must(st.RecordActionHistory(ctx, domain.ActionHistoryEntry{ActionID: "probe"})) }},
			step{"after a write from outside", func() {
				_, err := other.SetProperty(ctx, note.Ref(), "title", fmt.Sprint("Probe ", value()))
				outside(err)
			}},
		)
	}
	kinds, err := st.Kinds(ctx)
	must(err)
	for _, kind := range kinds {
		recs, err := st.List(ctx, domain.Query{Kind: kind, Limit: 1})
		must(err)
		if len(recs) == 0 {
			continue
		}
		ref := recs[0].Ref()
		a.ui.standOn(pageFocus)
		a.renderFrame(io.Discard, nil)
		a.deepLinkRecord(recs[0])
		look(fmt.Sprintf("%s of %s", a.ui.currentPage(), ref),
			step{"opened", nothing},
			step{"again", nothing},
			step{"after a write to it", func() { _, err := st.SetProperty(ctx, ref, "probe", value()); must(err) }},
			step{"after a write to it from outside", func() { _, err := other.SetProperty(ctx, ref, "probe", value()); outside(err) }},
			step{"after a relation to it", func() { _, err := st.Relate(ctx, note.Ref(), "references", ref, nil); must(err) }},
		)
	}
}
