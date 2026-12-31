package app

import (
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// A frame draws what the window has in memory. The write before it has put its record there.
func TestFramesReadNoTables(t *testing.T) {
	source := filepath.Join(t.TempDir(), "demo.db")
	seeded, err := store.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDefaults(t.Context(), seeded); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDemo(t.Context(), seeded); err != nil {
		t.Fatal(err)
	}
	if err := seeded.Close(); err != nil {
		t.Fatal(err)
	}
	st := frameStore(t, source)
	if _, err := st.CheckOutside(t.Context()); err != nil { // starts the watch, as a window does
		t.Fatal(err)
	}
	client, calls := frameClient(t, false)
	cat := catalog.NewDefault()
	a := New(Options{Store: st, Catalog: cat, Mux: client, Pipeline: client, Dispatcher: dispatch.New(st, cat, client, client)})
	a.SetSize(200, 56)
	note, err := st.Create(t.Context(), "note", "", map[string]any{"title": "Probe"})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := countFrameCalls(calls, func() { _, _ = st.Get(t.Context(), note.Ref()) }); n == 0 {
		t.Fatal("the counter does not count")
	}
	frame := func() { a.renderFrame(io.Discard, nil) }
	for _, id := range []pageID{pageFocus, pageFeed, pageTasks, pageAgents, pageByPane, pagePipelines, pageChecklists, pageQueues, pageUndoTree} {
		a.prepareFramePage(t, id)
		for i, before := range []func(){
			func() {},
			func() { a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'}) },
			func() {
				if _, err := st.SetProperty(t.Context(), note.Ref(), "title", fmt.Sprint("Probe ", id)); err != nil {
					t.Fatal(err)
				}
			},
			func() {
				if _, err := st.Relate(t.Context(), note.Ref(), "references", domain.Ref{Kind: "page", ID: string(id)}, nil); err != nil {
					t.Fatal(err)
				}
			},
		} {
			before()
			if n, _ := countFrameCalls(calls, frame); n != 0 {
				t.Errorf("%s, case %d: a frame asked the database %d times; read through store.Window", id, i, n)
			}
		}
	}
}
