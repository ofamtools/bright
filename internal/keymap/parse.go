package keymap

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ParseKey converts a single canonical key token (e.g. "enter", "esc", "ctrl+k",
// "alt+b", "tab", "backtab", "up", "space", "j", "G", "3") into a Key event with
// canonical Name, printable Rune (when applicable), and Raw terminal bytes.
func ParseKey(token string) (Key, error) {
	if token == "" {
		return Key{}, fmt.Errorf("empty key token")
	}
	if token == " " {
		return Key{Name: "space", Rune: ' ', Raw: []byte{' '}}, nil
	}

	lower := strings.ToLower(token)
	switch lower {
	case "enter", "return", "cr":
		return Key{Name: "enter", Raw: []byte{'\r'}}, nil
	case "esc", "escape", "ctrl+[":
		return Key{Name: "esc", Raw: []byte{0x1b}}, nil
	case "tab":
		return Key{Name: "tab", Raw: []byte{'\t'}}, nil
	case "backtab", "shift+tab", "s-tab":
		return Key{Name: "backtab", Raw: []byte("\x1b[Z")}, nil
	case "backspace", "bs", "bspace":
		return Key{Name: "backspace", Raw: []byte{0x7f}}, nil
	case "delete", "del":
		return Key{Name: "delete", Raw: []byte("\x1b[3~")}, nil
	case "insert", "ins":
		return Key{Name: "insert", Raw: []byte("\x1b[2~")}, nil
	case "space", "spc":
		return Key{Name: "space", Rune: ' ', Raw: []byte{' '}}, nil
	case "shift+space", "s-space", "shift+spc":
		return Key{Name: "shift+space", Rune: ' ', Raw: []byte("\x1b[32;2u")}, nil
	case "up":
		return Key{Name: "up", Raw: []byte("\x1b[A")}, nil
	case "down":
		return Key{Name: "down", Raw: []byte("\x1b[B")}, nil
	case "right":
		return Key{Name: "right", Raw: []byte("\x1b[C")}, nil
	case "left":
		return Key{Name: "left", Raw: []byte("\x1b[D")}, nil
	case "home":
		return Key{Name: "home", Raw: []byte("\x1b[H")}, nil
	case "end":
		return Key{Name: "end", Raw: []byte("\x1b[F")}, nil
	case "pgup", "pageup":
		return Key{Name: "pgup", Raw: []byte("\x1b[5~")}, nil
	case "pgdn", "pagedown":
		return Key{Name: "pgdn", Raw: []byte("\x1b[6~")}, nil
	case "shift+enter", "shift+return", "s-enter", "s-return":
		return Key{Name: "shift+enter", Raw: []byte("\x1b[13;2u")}, nil
	case "alt+enter", "alt+return", "m-enter":
		return Key{Name: "alt+enter", Raw: []byte{0x1b, '\r'}}, nil
	case "alt+backspace":
		return Key{Name: "alt+backspace", Raw: []byte{0x1b, 0x7f}}, nil
	case "alt+delete":
		return Key{Name: "alt+delete", Raw: []byte("\x1b[3;3~")}, nil
	case "ctrl+delete":
		return Key{Name: "ctrl+delete", Raw: []byte("\x1b[3;5~")}, nil
	case "ctrl+right":
		return Key{Name: "ctrl+right", Raw: []byte("\x1b[1;5C")}, nil
	case "ctrl+left":
		return Key{Name: "ctrl+left", Raw: []byte("\x1b[1;5D")}, nil
	case "alt+right":
		return Key{Name: "alt+right", Raw: []byte("\x1b[1;3C")}, nil
	case "alt+left":
		return Key{Name: "alt+left", Raw: []byte("\x1b[1;3D")}, nil
	case "ctrl+shift+o":
		return Key{Name: "ctrl+shift+o", Raw: []byte("\x1b[79;6u")}, nil
	case "ctrl+shift+i":
		return Key{Name: "ctrl+shift+i", Raw: []byte("\x1b[73;6u")}, nil
	case "ctrl+_":
		return Key{Name: "ctrl+_", Raw: []byte{0x1f}}, nil
	case "ctrl+space", "ctrl+spc":
		return Key{Name: "ctrl+space", Raw: []byte{0x00}}, nil
	case "ctrl+backspace":
		return Key{Name: "ctrl+backspace", Raw: []byte("\x1b[127;5u")}, nil
	case `ctrl+\`:
		return Key{Name: `ctrl+\`, Raw: []byte{0x1c}}, nil
	case "ctrl+]":
		return Key{Name: "ctrl+]", Raw: []byte{0x1d}}, nil
	case "ctrl+^":
		return Key{Name: "ctrl+^", Raw: []byte{0x1e}}, nil
	case "f1":
		return Key{Name: "f1", Raw: []byte("\x1bOP")}, nil
	case "f2":
		return Key{Name: "f2", Raw: []byte("\x1bOQ")}, nil
	case "f3":
		return Key{Name: "f3", Raw: []byte("\x1bOR")}, nil
	case "f4":
		return Key{Name: "f4", Raw: []byte("\x1bOS")}, nil
	case "f5":
		return Key{Name: "f5", Raw: []byte("\x1b[15~")}, nil
	case "f6":
		return Key{Name: "f6", Raw: []byte("\x1b[17~")}, nil
	case "f7":
		return Key{Name: "f7", Raw: []byte("\x1b[18~")}, nil
	case "f8":
		return Key{Name: "f8", Raw: []byte("\x1b[19~")}, nil
	case "f9":
		return Key{Name: "f9", Raw: []byte("\x1b[20~")}, nil
	case "f10":
		return Key{Name: "f10", Raw: []byte("\x1b[21~")}, nil
	case "f11":
		return Key{Name: "f11", Raw: []byte("\x1b[23~")}, nil
	case "f12":
		return Key{Name: "f12", Raw: []byte("\x1b[24~")}, nil
	case "f13":
		return Key{Name: "f13", Raw: []byte("\x1b[25~")}, nil
	case "f14":
		return Key{Name: "f14", Raw: []byte("\x1b[26~")}, nil
	case "f15":
		return Key{Name: "f15", Raw: []byte("\x1b[28~")}, nil
	case "f16":
		return Key{Name: "f16", Raw: []byte("\x1b[29~")}, nil
	case "f17":
		return Key{Name: "f17", Raw: []byte("\x1b[31~")}, nil
	case "f18":
		return Key{Name: "f18", Raw: []byte("\x1b[32~")}, nil
	case "f19":
		return Key{Name: "f19", Raw: []byte("\x1b[33~")}, nil
	case "f20":
		return Key{Name: "f20", Raw: []byte("\x1b[34~")}, nil
	}

	if rest, ok := strings.CutPrefix(lower, "ctrl+"); ok {
		if len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z' {
			return Key{Name: "ctrl+" + rest, Raw: []byte{byte(rest[0] - 'a' + 1)}}, nil
		}
		return Key{}, fmt.Errorf("unknown ctrl key %q", token)
	}
	if strings.HasPrefix(lower, "alt+") {
		rest := token[4:]
		r, sz := utf8.DecodeRuneInString(rest)
		if r != utf8.RuneError && sz == len(rest) {
			raw := append([]byte{0x1b}, []byte(rest)...)
			return Key{Name: fmt.Sprintf("alt+%c", r), Raw: raw}, nil
		}
		return Key{}, fmt.Errorf("unknown alt key %q", token)
	}

	r, sz := utf8.DecodeRuneInString(token)
	if r != utf8.RuneError && sz == len(token) {
		return Key{Name: token, Rune: r, Raw: []byte(token)}, nil
	}
	return Key{}, fmt.Errorf("unknown key %q", token)
}

// ParseKeySequence converts optional literal text (typed verbatim) followed by
// named key tokens (each token may contain space-separated chords like "g 3" or "j j enter")
// into a slice of decoded Key events.
func ParseKeySequence(tokens []string, text string) ([]Key, error) {
	var out []Key
	for _, r := range text {
		switch r {
		case '\r', '\n':
			out = append(out, Key{Name: "enter", Raw: []byte{'\r'}})
		case '\t':
			out = append(out, Key{Name: "tab", Raw: []byte{'\t'}})
		case ' ':
			out = append(out, Key{Name: "space", Rune: ' ', Raw: []byte{' '}})
		default:
			s := string(r)
			out = append(out, Key{Name: s, Rune: r, Raw: []byte(s)})
		}
	}
	for _, rawTok := range tokens {
		if rawTok == " " {
			out = append(out, Key{Name: "space", Rune: ' ', Raw: []byte{' '}})
			continue
		}
		for _, tok := range strings.Fields(rawTok) {
			k, err := ParseKey(tok)
			if err != nil {
				return nil, err
			}
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("keys or text is required")
	}
	return out, nil
}
