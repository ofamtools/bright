package keymap

import (
	"bytes"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
)

func TestDecodeShiftEnterAndAltEnterEncodings(t *testing.T) {
	cases := []struct {
		label string
		raw   []byte
		want  string
		runeW rune
	}{
		// Kitty CSI-u Shift+Enter variants
		{"kitty shift+enter", []byte("\x1b[13;2u"), "shift+enter", 0},
		{"kitty shift+enter press", []byte("\x1b[13;2:1u"), "shift+enter", 0},
		{"kitty shift+enter repeat", []byte("\x1b[13;2:2u"), "shift+enter", 0},
		{"kitty shift+enter shifted-cp", []byte("\x1b[13:13;2u"), "shift+enter", 0},
		{"kitty shift+enter base-layout", []byte("\x1b[13::13;2:1u"), "shift+enter", 0},
		{"kitty shift+enter capslock", []byte("\x1b[13;66u"), "shift+enter", 0},
		{"kitty shift+enter numlock", []byte("\x1b[13;130u"), "shift+enter", 0},
		{"kitty shift+kp_enter", []byte("\x1b[57414;2u"), "shift+enter", 0},
		{"kitty shift+lf", []byte("\x1b[10;2u"), "shift+enter", 0},
		{"kitty shift+lf press", []byte("\x1b[10;2:1u"), "shift+enter", 0},
		// xterm modifyOtherKeys Shift+Enter variants
		{"modifyOtherKeys shift+enter", []byte("\x1b[27;2;13~"), "shift+enter", 0},
		{"modifyOtherKeys shift+lf", []byte("\x1b[27;2;10~"), "shift+enter", 0},
		// Kitty key-release must NOT fire shift+enter a second time
		{"kitty shift+enter release", []byte("\x1b[13;2:3u"), "release:shift+enter", 0},
		// Alt+Enter across legacy, Kitty CSI-u, and modifyOtherKeys
		{"legacy alt+enter cr", []byte{0x1b, '\r'}, "alt+enter", 0},
		{"legacy alt+enter lf", []byte{0x1b, '\n'}, "alt+enter", 0},
		{"kitty alt+enter", []byte("\x1b[13;3u"), "alt+enter", 0},
		{"kitty alt+enter press", []byte("\x1b[13;3:1u"), "alt+enter", 0},
		{"kitty alt+kp_enter", []byte("\x1b[57414;3u"), "alt+enter", 0},
		{"kitty alt+lf", []byte("\x1b[10;3u"), "alt+enter", 0},
		{"modifyOtherKeys alt+enter", []byte("\x1b[27;3;13~"), "alt+enter", 0},
		{"modifyOtherKeys alt+lf", []byte("\x1b[27;3;10~"), "alt+enter", 0},
		// Companion keys under Kitty / modifyOtherKeys
		{"kitty plain enter", []byte("\x1b[13u"), "enter", 0},
		{"kitty kp_enter", []byte("\x1b[57414u"), "enter", 0},
		{"kitty esc", []byte("\x1b[27u"), "esc", 0},
		{"kitty tab", []byte("\x1b[9u"), "tab", 0},
		{"kitty shift+tab", []byte("\x1b[9;2u"), "backtab", 0},
		{"kitty shift+tab press", []byte("\x1b[9;2:1u"), "backtab", 0},
		{"modifyOtherKeys shift+tab", []byte("\x1b[27;2;9~"), "backtab", 0},
		{"kitty ctrl+underscore shifted", []byte("\x1b[45:95;6u"), "ctrl+_", 0},
		{"kitty ctrl+underscore direct", []byte("\x1b[95;5u"), "ctrl+_", 0},
		{"modifyOtherKeys ctrl+underscore", []byte("\x1b[27;6;95~"), "ctrl+_", 0},
		{"kitty space capslock keeps rune", []byte("\x1b[32;65u"), "space", ' '},
		{"kitty shift+space inserts space", []byte("\x1b[32;2u"), "shift+space", ' '},
		{"kitty shift+space press inserts space", []byte("\x1b[32;2:1u"), "shift+space", ' '},
		{"kitty shift+space capslock inserts space", []byte("\x1b[32;66u"), "shift+space", ' '},
		{"modifyOtherKeys shift+space inserts space", []byte("\x1b[27;2;32~"), "shift+space", ' '},
		{"kitty shift+space release drops rune", []byte("\x1b[32;2:3u"), "release:shift+space", 0},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			keys := DecodeKeys(tc.raw)
			if len(keys) != 1 {
				t.Fatalf("DecodeKeys(%q) returned %d keys: %+v", tc.raw, len(keys), keys)
			}
			if keys[0].Name != tc.want || keys[0].Rune != tc.runeW {
				t.Fatalf("DecodeKeys(%q) = {Name:%q Rune:%q}, want {Name:%q Rune:%q}",
					tc.raw, keys[0].Name, keys[0].Rune, tc.want, tc.runeW)
			}
		})
	}
}

func TestShiftEnterResolvesIdenticallyToAltEnterInInsertMode(t *testing.T) {
	res := NewResolver(catalog.NewDefault(), nil)
	facts := domain.Facts{MajorMode: "insert"}

	seqs := [][]byte{
		[]byte("\x1b[13;2u"),
		[]byte("\x1b[13;2:1u"),
		[]byte("\x1b[13:13;2u"),
		[]byte("\x1b[27;2;13~"),
		[]byte("\x1b[57414;2u"),
		[]byte("\x1b\r"),
		[]byte("\x1b[13;3u"),
		[]byte("\x1b[27;3;13~"),
	}
	for _, seq := range seqs {
		keys := DecodeKeys(seq)
		if len(keys) != 1 {
			t.Fatalf("DecodeKeys(%q) = %+v", seq, keys)
		}
		m := res.Feed(keys[0].Name, facts)
		if !m.Matched || m.Binding.Action != "ui.readline" || m.Binding.Args["operation"] != "newline" {
			t.Fatalf("seq %q (key %q) resolved to %+v, want ui.readline newline", seq, keys[0].Name, m)
		}
	}

	// Release event must not trigger newline.
	rel := DecodeKeys([]byte("\x1b[13;2:3u"))
	if m := res.Feed(rel[0].Name, facts); m.Matched {
		t.Fatalf("key release %q unexpectedly matched %+v", rel[0].Name, m)
	}
}

func TestKeyLegacyRawForPTYMultiplexing(t *testing.T) {
	cases := []struct {
		label string
		raw   []byte
		want  []byte
	}{
		{"kitty esc -> 0x1b", []byte("\x1b[27u"), []byte{0x1b}},
		{"kitty enter -> CR", []byte("\x1b[13u"), []byte{'\r'}},
		{"kitty tab -> TAB", []byte("\x1b[9u"), []byte{'\t'}},
		{"kitty shift+tab -> CSI Z", []byte("\x1b[9;2u"), []byte("\x1b[Z")},
		{"modifyOtherKeys shift+tab -> CSI Z", []byte("\x1b[27;2;9~"), []byte("\x1b[Z")},
		{"kitty backspace -> DEL", []byte("\x1b[127u"), []byte{0x7f}},
		{"kitty ctrl+c -> 0x03", []byte("\x1b[99;5u"), []byte{0x03}},
		{"modifyOtherKeys ctrl+c -> 0x03", []byte("\x1b[27;5;99~"), []byte{0x03}},
		{"kitty ctrl+a -> 0x01", []byte("\x1b[97;5u"), []byte{0x01}},
		{"kitty ctrl+space -> 0x00", []byte("\x1b[32;5u"), []byte{0x00}},
		{"kitty shift+space -> space", []byte("\x1b[32;2u"), []byte{' '}},
		{"modifyOtherKeys shift+space -> space", []byte("\x1b[27;2;32~"), []byte{' '}},
		{"kitty ctrl+_ -> 0x1f", []byte("\x1b[45:95;6u"), []byte{0x1f}},
		{"kitty alt+enter -> ESC CR", []byte("\x1b[13;3u"), []byte{0x1b, '\r'}},
		{"kitty alt+b -> ESC b", []byte("\x1b[98;3u"), []byte{0x1b, 'b'}},
		{"kitty alt+backspace -> ESC DEL", []byte("\x1b[127;3u"), []byte{0x1b, 0x7f}},
		{"kitty shift+enter -> CR (safe for legacy PTYs)", []byte("\x1b[13;2u"), []byte{'\r'}},
		{"modifyOtherKeys shift+enter -> CR (safe for legacy PTYs)", []byte("\x1b[27;2;13~"), []byte{'\r'}},
		{"kitty release dropped", []byte("\x1b[13;2:3u"), nil},
		{"legacy ctrl+c unchanged", []byte{0x03}, []byte{0x03}},
		{"arrow unchanged", []byte("\x1b[A"), []byte("\x1b[A")},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			keys := DecodeKeys(tc.raw)
			if len(keys) != 1 {
				t.Fatalf("DecodeKeys(%q) = %+v", tc.raw, keys)
			}
			got := keys[0].LegacyRaw()
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("LegacyRaw(%q -> %q) = %x, want %x", tc.raw, keys[0].Name, got, tc.want)
			}
		})
	}
}
