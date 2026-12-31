package app

import (
	"bytes"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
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

func TestLiveAgentEscapeGuard(t *testing.T) {
	mb := &spyMuxBackend{panes: map[string]mux.PaneInfo{
		"agent": {ID: "agent", Harness: "codex", Status: "running", Alive: true},
		"shell": {ID: "shell", Harness: "zsh", Status: "running", Alive: true},
	}}
	a, st := newClipboardTestApp(t, mb)
	escape := keymap.Key{Name: "esc", Raw: []byte{0x1b}}
	for _, tc := range []struct {
		name         string
		keys         []string
		detach, send bool
	}{
		{name: "dismiss", keys: []string{"esc"}},
		{name: "default", keys: []string{"enter"}},
		{name: "detach", keys: []string{"j", "enter"}, detach: true},
		{name: "interrupt", keys: []string{"j", "j", "enter"}, send: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mb.writes = nil
			a.ui.attachTerminal("agent")
			a.HandleKeyForTest(escape)
			if !a.ui.showsOverlay(overlayPicker) || len(mb.writes) != 0 {
				t.Fatal("expected a choice before forwarding any input")
			}
			if tc.name == "default" {
				p, ok := a.over.activePickerPage()
				if !ok {
					t.Fatal("expected the shared picker")
				}
				rows := p.Filtered(nil)
				if len(rows) != 3 || rows[0].Label != "OK" || rows[1].Label != "Detach" || rows[2].Label != "Interrupt Agent" {
					t.Fatalf("unexpected escape choices: %v", rows)
				}
			}
			pressKeys(a, tc.keys...)
			id, live := a.ui.attachedTerminal()
			if a.ui.hasOverlay() || live == tc.detach || (live && id != "agent") {
				t.Fatalf("unexpected state after choice: pane=%q live=%v overlay=%q", id, live, a.ui.currentOverlay())
			}
			got := mb.writes["agent"]
			if tc.send && (len(got) != 1 || !bytes.Equal(got[0], escape.Raw)) || !tc.send && len(mb.writes) != 0 {
				t.Fatalf("unexpected writes: %v", mb.writes)
			}
		})
	}
	a.ui.attachTerminal("shell")
	a.HandleKeyForTest(escape)
	if got := mb.writes["shell"]; len(got) != 1 || !bytes.Equal(got[0], escape.Raw) {
		t.Fatalf("shell escape writes: %v", got)
	}
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: "terminal.guard_agent_escape"}, "value", false); err != nil {
		t.Fatal(err)
	}
	mb.writes = nil
	a.ui.attachTerminal("agent")
	a.HandleKeyForTest(escape)
	if got := mb.writes["agent"]; a.ui.hasOverlay() || len(got) != 1 || !bytes.Equal(got[0], escape.Raw) {
		t.Fatalf("unguarded agent escape writes: %v", got)
	}
}
