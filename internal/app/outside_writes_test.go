package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// A write by another process shows in an open app within a second, and a title being typed
// at that moment is kept.
func TestOutsideWriteAppearsInAnOpenApp(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "bright.db")
	open := func() *store.Store {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	mine := open()
	if err := store.SeedDefaults(ctx, mine); err != nil {
		t.Fatal(err)
	}
	if _, err := mine.Create(ctx, "task", "task-1", map[string]any{"title": "First", "status": "todo", "order": 10}); err != nil {
		t.Fatal(err)
	}
	other := open()

	a := newTestAppWithStore(t, mine)
	a.SetSize(120, 36)
	render := func() string {
		if _, _, err := a.RenderFrame(&bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		return screenText(a)
	}
	press := func(keys ...string) {
		for _, k := range keys {
			key := keymap.Key{Name: k}
			if len(k) == 1 {
				key.Rune = rune(k[0])
			}
			a.HandleKeyForTest(key)
		}
	}
	a.switchPage(pageTasks)
	render()
	press("A", "x", "y")
	if !strings.Contains(render(), "Firstxy") {
		t.Fatal("the title is not being edited")
	}
	watch, stop := context.WithCancel(ctx)
	defer stop()
	go mine.WatchOutside(watch, outsideEvery)
	time.Sleep(50 * time.Millisecond)
	before := mine.Epoch()

	if _, err := other.Create(ctx, "task", "task-2", map[string]any{"title": "From the CLI", "status": "todo", "order": 20}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for mine.Epoch() == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if text := render(); !strings.Contains(text, "From the CLI") || !strings.Contains(text, "Firstxy") {
		t.Fatalf("want the new task and the edit in progress:\n%s", text)
	}
	press("z", "esc")
	render()
	if rec, err := other.Get(ctx, domain.Ref{Kind: "task", ID: "task-1"}); err != nil || rec.Title() != "Firstxyz" {
		t.Errorf("edited title saved as %q (%v)", rec.Title(), err)
	}

	// Our own writes, and reads by others, are not outside writes.
	settled := mine.Epoch()
	if _, err := other.List(ctx, domain.Query{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(outsideEvery + 100*time.Millisecond)
	if got := mine.Epoch(); got != settled {
		t.Errorf("epoch moved from %d to %d although nothing changed outside", settled, got)
	}
}
