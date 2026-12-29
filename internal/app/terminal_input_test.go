package app

import (
	"bytes"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

func TestHandleTerminalKeyForwardsLegacyRawForKittySequences(t *testing.T) {
	mb := &spyMuxBackend{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Shell", Status: "running", Alive: true},
		},
	}
	a, _ := newClipboardTestApp(t, mb)
	a.ui.majorMode = "terminal"
	a.ui.activeTermPaneID = "pane-1"

	cases := []struct {
		name  string
		input []byte
		want  []byte
	}{
		{name: "kitty ctrl+c", input: []byte("\x1b[99;5u"), want: []byte{0x03}},
		{name: "kitty esc", input: []byte("\x1b[27u"), want: []byte{0x1b}},
		{name: "kitty backtab", input: []byte("\x1b[9;2u"), want: []byte("\x1b[Z")},
		{name: "kitty shift+enter", input: []byte("\x1b[13;2u"), want: []byte{'\r'}},
		{name: "kitty key release ignored", input: []byte("\x1b[97;1:3u"), want: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mb.writes = nil
			keys := keymap.DecodeKeys(tc.input)
			if len(keys) != 1 {
				t.Fatalf("DecodeKeys(%q) returned %d keys, want 1", tc.input, len(keys))
			}
			a.HandleKeyForTest(keys[0])
			got := mb.writes["pane-1"]
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("expected no PTY write for %s, got %q", tc.name, got)
				}
				return
			}
			if len(got) != 1 || !bytes.Equal(got[0], tc.want) {
				t.Fatalf("PTY write = %q, want [%q]", got, tc.want)
			}
		})
	}
}
