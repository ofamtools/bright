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
	case "esc", "escape":
		return Key{Name: "esc", Raw: []byte{0x1b}}, nil
	case "tab":
		return Key{Name: "tab", Raw: []byte{'\t'}}, nil
	case "backtab", "shift+tab", "s-tab":
		return Key{Name: "backtab", Raw: []byte("\x1b[Z")}, nil
	case "backspace", "bs", "bspace":
		return Key{Name: "backspace", Raw: []byte{0x7f}}, nil
	case "delete", "del":
		return Key{Name: "delete", Raw: []byte("\x1b[3~")}, nil
	case "space", "spc":
		return Key{Name: "space", Rune: ' ', Raw: []byte{' '}}, nil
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
