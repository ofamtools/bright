package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

func TestPasteGoesInOnePieceToThePaneItBeganIn(t *testing.T) {
	b := &spyMuxBackend{panes: map[string]mux.PaneInfo{
		"pane-1": {ID: "pane-1", Status: "running", Alive: true},
		"pane-2": {ID: "pane-2", Status: "running", Alive: true},
	}}
	a, _ := newClipboardTestApp(t, b)
	var d keymap.Decoder
	read := func(pane, input string) {
		a.ui.majorMode, a.ui.activeTermPaneID = "terminal", pane
		for _, k := range d.Decode([]byte(input), 0) {
			a.HandleKeyForTest(k)
		}
	}
	// ctrl+a, ctrl+v and shift+enter are text here, not keys.
	read("pane-1", "\x1b[200~one\x01\x16\r")
	a.ui.activeTermPaneID = "pane-2"
	a.HandleKeyForTest(keymap.Key{Name: "x", Rune: 'x', Raw: []byte("x")})
	read("pane-2", "\x1b[13;2u\xfftwo\x1b[201~y")
	for pane, want := range map[string]string{
		"pane-1": "\x1b[200~|one\x01\x16\r|\x1b[13;2u\xfftwo|\x1b[201~",
		"pane-2": "x|y",
	} {
		var got []string
		for _, w := range b.writes[pane] {
			got = append(got, string(w))
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%s got %q", pane, got)
		}
	}
}
