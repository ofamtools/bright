package app

import (
	"context"
	"io"
	"strings"
	"testing"

	"bright/internal/keymap"
	"bright/internal/mux"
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
	if !a.dialogOpen() {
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

// A page that an agent asks for comes up at the next frame, and no key goes on into what the owner
// typed in before.
func TestAPageFromOutsideOpensInThisWindow(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 42)
	outside := &pageMux{Backend: a.mux}
	a.mux = outside
	a.hearPages()
	a.ui.majorMode = "insert"
	outside.ask("tasks")
	a.RenderFrame(io.Discard)
	if a.ui.page != pageTasks || a.ui.typing() {
		t.Fatalf("on %q, still typing %v", a.ui.page, a.ui.typing())
	}
	outside.ask("nowhere")
	a.RenderFrame(io.Discard)
	if a.ui.page != pageTasks || !strings.Contains(a.ui.statusMsg, "nowhere") {
		t.Fatalf("a wrong name leads to %q and says %q", a.ui.page, a.ui.statusMsg)
	}
}
