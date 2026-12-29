package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestAppSendActionExecutesKeystrokes(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 42)

	// Send chord `g 5` to jump to [5] Tasks.
	res, err := a.dispatcher.Execute(context.Background(), "app.send", map[string]any{
		"keys": []string{"g", "5"},
	})
	if err != nil {
		t.Fatalf("app.send g 5: %v", err)
	}
	if !strings.Contains(res.Message, "Sent 2 key(s)") {
		t.Fatalf("unexpected message: %q", res.Message)
	}
	if a.ui.page != pageTasks {
		t.Fatalf("page = %q, want %q", a.ui.page, pageTasks)
	}

	// Open command palette via `:`, type "about", then escape twice to close.
	if _, err := a.dispatcher.Execute(context.Background(), "app.send", map[string]any{
		"keys": ":",
	}); err != nil {
		t.Fatalf("app.send ':': %v", err)
	}
	if a.ui.overlay != overlayPalette {
		t.Fatalf("overlay = %q, want %q", a.ui.overlay, overlayPalette)
	}
	if _, err := a.dispatcher.Execute(context.Background(), "app.send", map[string]any{
		"text": "about",
		"keys": []string{"esc", "esc"},
	}); err != nil {
		t.Fatalf("app.send text+esc: %v", err)
	}
	if a.ui.overlay != overlayNone {
		t.Fatalf("overlay = %q after esc esc, want none", a.ui.overlay)
	}
}

func TestAppSendCommandTargetAndPalettePrompt(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 42)

	sp, ok := a.catalog.Get("app.send")
	if !ok {
		t.Fatalf("app.send missing from catalog")
	}
	if target, asks := a.commandTarget(sp); target.ID != "" || asks != "keys" {
		t.Fatalf("commandTarget(app.send) = (%v, %q), want (empty, \"keys\")", target, asks)
	}

	// Triggering app.send with no args from palette opens the Send Keystrokes dialog.
	a.paletteAction(sp)
	if !a.over.dialogOpen() {
		t.Fatalf("expected input dialog to open for app.send without args")
	}
	for _, r := range "g 4" {
		if r == ' ' {
			a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' ', Raw: []byte{' '}})
		} else {
			a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r, Raw: []byte(string(r))})
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter", Raw: []byte{'\r'}})
	if a.ui.page != pageAgents {
		t.Fatalf("page = %q after submitting 'g 4' in Send Keystrokes dialog, want %q", a.ui.page, pageAgents)
	}
}

// pageMux is a daemon that hands over the pages that others ask for.
type pageMux struct {
	mux.Backend
	ask func(page string)
}

func (m *pageMux) SetPageCallback(fn func(page string)) { m.ask = fn }

// askedFromOutside is a window, and what asks it for a page and draws the next frame.
func askedFromOutside(t *testing.T) (*App, func(page string)) {
	a, st, _ := newReplyRig(t, 140, 42)
	mustCreate(t, st, "page", "p1", map[string]any{"title": "Road map", "slug": "road"})
	a.refreshCacheIfNeeded()
	outside := &pageMux{Backend: a.mux}
	a.mux = outside
	a.hearPages()
	return a, func(page string) {
		outside.ask(page)
		a.RenderFrame(io.Discard)
	}
}

// A page that an agent asks for comes up at the next frame.
func TestAPageFromOutsideOpensInThisWindow(t *testing.T) {
	a, ask := askedFromOutside(t)
	if ask("tasks"); a.ui.page != pageTasks {
		t.Fatalf("on %q", a.ui.page)
	}
	if ask("nowhere"); a.ui.page != pageTasks || !strings.Contains(a.ui.statusMsg, "nowhere") {
		t.Fatalf("a wrong name leads to %q and says %q", a.ui.page, a.ui.statusMsg)
	}
}

// Who types, or has something open, stays there with all of it, and reads which page it is about.
func TestAPageFromOutsideLeavesTheOwnerAtWhatHeTypes(t *testing.T) {
	for name, begin := range map[string]func(a *App){
		"reply":     func(a *App) { showAt(t, a, pageFeed, "turn-3"); press(a, "r", "h", "e") },
		"filter":    func(a *App) { a.openReleases(); press(a, "/", "h", "e") },
		"palette":   func(a *App) { press(a, ":", "h", "e") },
		"live pane": func(a *App) { a.ui.page, a.ui.majorMode, a.ui.activeTermPaneID = pageAgents, "terminal", "pane-3" },
	} {
		t.Run(name, func(t *testing.T) {
			a, ask := askedFromOutside(t)
			begin(a)
			a.RenderFrame(io.Discard)
			state := func() string {
				return fmt.Sprint(a.ui.page, a.inputMode(), a.ui.overlay, a.ui.activeTermPaneID, a.reply.Text(), a.ui.pageSearch(), a.ui.overlayBuf.String())
			}
			before := state()
			if a.takesPage() || name != "live pane" && !strings.Contains(before, "he") {
				t.Fatalf("nothing is typed: %s", before)
			}
			for page, want := range map[string]string{
				"tasks": "An agent asks you to look at Tasks", "releases": "An agent asks you to look at Releases",
				"page:p1": "An agent asks you to look at Road map", "nowhere": "not there: nowhere",
				" my questions ": "An agent asks you to look at My questions", "release": "not there: release",
			} {
				if ask(page); state() != before || !strings.Contains(a.ui.statusMsg, want) {
					t.Errorf("%s: %s, was %s; it says %q", page, state(), before, a.ui.statusMsg)
				}
			}
		})
	}
}

// An agent makes a page and asks for it at once, in another process. The window has drawn before
// that, and nobody has told it yet that something was written.
func TestAPageFromOutsideMayBeNewerThanTheLastFrame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bright.db")
	open := func() *store.Store {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	mine, agents := open(), open()
	if err := store.SeedDefaults(t.Context(), mine); err != nil {
		t.Fatal(err)
	}
	cat, outside := catalog.NewDefault(), &pageMux{Backend: &hubMux{recent: map[string][]string{}}}
	a := New(Options{Store: mine, Catalog: cat, Mux: outside, Dispatcher: dispatch.New(mine, cat, nil, nil)})
	a.SetSize(140, 42)
	ask := func(id, title string) {
		a.RenderFrame(io.Discard)
		mustCreate(t, agents, "page", id, map[string]any{"title": title})
		outside.ask("page:" + id)
		a.RenderFrame(io.Discard)
	}
	if ask("idle", "Road map"); a.openPageID() != "idle" {
		t.Fatalf("on %q, it says %q", a.shownPageKey(), a.ui.statusMsg)
	}
	press(a, ":", "h", "e")
	if ask("typing", "Second map"); a.openPageID() != "idle" || a.ui.statusMsg != "An agent asks you to look at Second map" {
		t.Fatalf("on %q, it says %q", a.shownPageKey(), a.ui.statusMsg)
	}
}
