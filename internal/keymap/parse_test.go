package keymap

import (
	"bytes"
	"testing"
)

func TestParseKey(t *testing.T) {
	cases := []struct {
		in   string
		name string
		r    rune
		raw  []byte
	}{
		{"enter", "enter", 0, []byte{'\r'}},
		{"RETURN", "enter", 0, []byte{'\r'}},
		{"esc", "esc", 0, []byte{0x1b}},
		{"tab", "tab", 0, []byte{'\t'}},
		{"shift+tab", "backtab", 0, []byte("\x1b[Z")},
		{"backspace", "backspace", 0, []byte{0x7f}},
		{"space", "space", ' ', []byte{' '}},
		{" ", "space", ' ', []byte{' '}},
		{"ctrl+a", "ctrl+a", 0, []byte{0x01}},
		{"ctrl+k", "ctrl+k", 0, []byte{0x0b}},
		{"alt+b", "alt+b", 0, []byte{0x1b, 'b'}},
		{"alt+A", "alt+A", 0, []byte{0x1b, 'A'}},
		{"up", "up", 0, []byte("\x1b[A")},
		{"shift+enter", "shift+enter", 0, []byte("\x1b[13;2u")},
		{"shift+return", "shift+enter", 0, []byte("\x1b[13;2u")},
		{"s-enter", "shift+enter", 0, []byte("\x1b[13;2u")},
		{"alt+enter", "alt+enter", 0, []byte{0x1b, '\r'}},
		{"alt+return", "alt+enter", 0, []byte{0x1b, '\r'}},
		{"j", "j", 'j', []byte("j")},
		{"G", "G", 'G', []byte("G")},
		{"3", "3", '3', []byte("3")},
		{":", ":", ':', []byte(":")},
	}
	for _, tc := range cases {
		got, err := ParseKey(tc.in)
		if err != nil {
			t.Fatalf("ParseKey(%q): unexpected error: %v", tc.in, err)
		}
		if got.Name != tc.name || got.Rune != tc.r || !bytes.Equal(got.Raw, tc.raw) {
			t.Errorf("ParseKey(%q) = %+v, want {Name:%q Rune:%q Raw:%x}", tc.in, got, tc.name, tc.r, tc.raw)
		}
	}

	for _, bad := range []string{"", "ctrl+", "ctrl+12", "alt+foo", "notakey"} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q): expected error, got nil", bad)
		}
	}
}

func TestParseKeySequence(t *testing.T) {
	keys, err := ParseKeySequence([]string{"g 3", "ctrl+k", "esc"}, "")
	if err != nil {
		t.Fatalf("ParseKeySequence: %v", err)
	}
	wantNames := []string{"g", "3", "ctrl+k", "esc"}
	if len(keys) != len(wantNames) {
		t.Fatalf("got %d keys (%v), want %d", len(keys), keys, len(wantNames))
	}
	for i, want := range wantNames {
		if keys[i].Name != want {
			t.Errorf("key[%d] = %q, want %q", i, keys[i].Name, want)
		}
	}

	// Literal text comes first, followed by named keys (e.g. text + enter).
	keys, err = ParseKeySequence([]string{"enter"}, "hi there")
	if err != nil {
		t.Fatalf("ParseKeySequence(text+keys): %v", err)
	}
	wantText := []string{"h", "i", "space", "t", "h", "e", "r", "e", "enter"}
	if len(keys) != len(wantText) {
		t.Fatalf("got %d keys, want %d", len(keys), len(wantText))
	}
	for i, want := range wantText {
		if keys[i].Name != want {
			t.Errorf("text key[%d] = %q, want %q", i, keys[i].Name, want)
		}
	}

	if _, err := ParseKeySequence(nil, ""); err == nil {
		t.Fatalf("expected error on empty sequence")
	}
}
