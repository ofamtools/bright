package app

import (
	"bytes"
	"os"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"pgregory.net/rapid"
)

type appMachine struct {
	app *App
	st  *store.Store
	out bytes.Buffer
}

func (m *appMachine) init(t *rapid.T) {
	dir, err := os.MkdirTemp("", "bright-rapid")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	st, err := openFilled(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	cat := catalog.NewDefault()
	mx := mux.New(nil)
	pipe := pipeline.NewEngine(st, mx, nil)
	disp := dispatch.New(st, cat, mx, pipe)

	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        mx,
		Pipeline:   pipe,
		Dispatcher: disp,
		Demo:       false,
	})
	w := rapid.IntRange(60, 220).Draw(t, "initW")
	h := rapid.IntRange(18, 60).Draw(t, "initH")
	a.SetSize(w, h)

	m.app = a
	m.st = st
	t.Cleanup(func() {
		mx.StopAll()
		_ = st.Close()
	})
}

func (m *appMachine) SendKey(t *rapid.T) {
	k := rapid.SampledFrom([]keymap.Key{
		{Name: "j", Rune: 'j'},
		{Name: "k", Rune: 'k'},
		{Name: "h", Rune: 'h'},
		{Name: "l", Rune: 'l'},
		{Name: "[", Rune: '['},
		{Name: "]", Rune: ']'},
		{Name: "1", Rune: '1'},
		{Name: "2", Rune: '2'},
		{Name: "3", Rune: '3'},
		{Name: "4", Rune: '4'},
		{Name: "5", Rune: '5'},
		{Name: "6", Rune: '6'},
		{Name: "7", Rune: '7'},
		{Name: "8", Rune: '8'},
		{Name: ":", Rune: ':'},
		{Name: ";", Rune: ';'},
		{Name: "?", Rune: '?'},
		{Name: "/", Rune: '/'},
		{Name: "i", Rune: 'i'},
		{Name: "e", Rune: 'e'},
		{Name: "I", Rune: 'I'},
		{Name: "T", Rune: 'T'},
		{Name: "V", Rune: 'V'},
		{Name: "p", Rune: 'p'},
		{Name: "D", Rune: 'D'},
		{Name: "u", Rune: 'u'},
		{Name: "tab"},
		{Name: "shift+tab"},
		{Name: "ctrl+d"},
		{Name: "ctrl+u"},
		{Name: "enter"},
		{Name: "esc"},
		{Name: "backspace"},
		{Name: "a", Rune: 'a'},
		{Name: "x", Rune: 'x'},
	}).Draw(t, "key")
	m.app.HandleKeyForTest(k)
}

func (m *appMachine) Resize(t *rapid.T) {
	w := rapid.IntRange(40, 240).Draw(t, "w")
	h := rapid.IntRange(12, 70).Draw(t, "h")
	m.app.SetSize(w, h)
}

func (m *appMachine) UnwindWithEsc(t *rapid.T) {
	// Live PTY passthrough detaches via leader `ctrl+a d` (raw Esc passes through to the PTY).
	if m.app.ui.majorMode == "terminal" {
		m.app.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
		m.app.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	}
	// Never-Trapped Invariant: at most 4 Esc presses from ANY non-PTY state must return
	// to a clean non-overlay normal browsing state (never trapped in an overlay/insert mode).
	for i := 0; i < 4; i++ {
		m.app.HandleKeyForTest(keymap.Key{Name: "esc"})
	}
	ui := m.app.ui
	if ui.overlay != overlayNone {
		t.Fatalf("still trapped in overlay %q after 4 Esc presses (page=%s, majorMode=%s)", ui.overlay, ui.page, ui.majorMode)
	}
	if ui.majorMode != "normal" {
		t.Fatalf("still trapped in majorMode %q after 4 Esc presses (page=%s, overlay=%s)", ui.majorMode, ui.page, ui.overlay)
	}
	hosted, _ := m.app.hostedFacts()
	if ui.searchEditing || m.app.tasksEditing() || hosted.Editing {
		t.Fatalf("still trapped in inline edit (search=%v task=%v q=%v) after 4 Esc presses",
			ui.searchEditing, m.app.tasksEditing(), hosted.Editing)
	}
}

func (m *appMachine) Check(t *rapid.T) {
	m.out.Reset()
	m.app.RenderFrame(&m.out)
}

func TestAppStateMachineRapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := &appMachine{}
		m.init(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}
