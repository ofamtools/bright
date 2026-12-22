package keymap

import (
	"fmt"
	"unicode/utf8"
)

// Key is an immutable decoded terminal key event.
type Key struct {
	Name string // canonical name: "a", "enter", "esc", "ctrl+a", "up", "tab", "backtab", etc.
	Rune rune   // non-zero for printable character input
	Raw  []byte // exact raw bytes for zero-latency PTY passthrough
}

// DecodeKeys parses a raw terminal read buffer into zero or more Key events.
// Preserves exact raw bytes so terminal passthrough mode forwards sequences verbatim.
func DecodeKeys(buf []byte) []Key {
	var out []Key
	i := 0
	for i < len(buf) {
		b := buf[i]
		if b == 0x1b {
			// Standalone ESC or CSI / SS3 / Alt sequence.
			if i+1 >= len(buf) {
				out = append(out, Key{Name: "esc", Raw: []byte{0x1b}})
				i++
				continue
			}
			next := buf[i+1]
			if next == '[' {
				// CSI sequence: ESC [ <params> <final 0x40..0x7E>
				end := i + 2
				for end < len(buf) && (buf[end] < 0x40 || buf[end] > 0x7e) {
					end++
				}
				if end < len(buf) {
					seq := buf[i : end+1]
					out = append(out, decodeCSI(seq))
					i = end + 1
					continue
				}
				out = append(out, Key{Name: "esc", Raw: []byte{0x1b}})
				i++
				continue
			}
			if next == 'O' && i+2 < len(buf) {
				seq := buf[i : i+3]
				out = append(out, decodeSS3(seq))
				i += 3
				continue
			}
			// Alt + enter (newline without submit) or Alt + backspace or Alt + rune
			if next == '\r' || next == '\n' {
				out = append(out, Key{Name: "alt+enter", Raw: []byte{0x1b, next}})
				i += 2
				continue
			}
			if next == 0x7f || next == 0x08 {
				out = append(out, Key{Name: "alt+backspace", Raw: []byte{0x1b, next}})
				i += 2
				continue
			}
			r, sz := utf8.DecodeRune(buf[i+1:])
			raw := append([]byte(nil), buf[i:i+1+sz]...)
			out = append(out, Key{Name: fmt.Sprintf("alt+%c", r), Raw: raw})
			i += 1 + sz
			continue
		}

		// Control bytes
		switch b {
		case '\r':
			out = append(out, Key{Name: "enter", Raw: []byte{b}})
			i++
		case '\n':
			out = append(out, Key{Name: "ctrl+j", Raw: []byte{b}})
			i++
		case '\t':
			out = append(out, Key{Name: "tab", Raw: []byte{b}})
			i++
		case 0x7f, 0x08:
			out = append(out, Key{Name: "backspace", Raw: []byte{b}})
			i++
		case 0x1f:
			out = append(out, Key{Name: "ctrl+_", Raw: []byte{b}})
			i++
		case ' ':
			out = append(out, Key{Name: "space", Rune: ' ', Raw: []byte{' '}})
			i++
		default:
			if b >= 1 && b <= 26 {
				ch := rune('a' + (b - 1))
				out = append(out, Key{Name: fmt.Sprintf("ctrl+%c", ch), Raw: []byte{b}})
				i++
				continue
			}
			r, sz := utf8.DecodeRune(buf[i:])
			if r == utf8.RuneError && sz == 1 {
				i++
				continue
			}
			raw := append([]byte(nil), buf[i:i+sz]...)
			out = append(out, Key{Name: string(r), Rune: r, Raw: raw})
			i += sz
		}
	}
	return out
}

func decodeCSI(seq []byte) Key {
	raw := append([]byte(nil), seq...)
	body := string(seq[2:])
	switch body {
	case "A":
		return Key{Name: "up", Raw: raw}
	case "B":
		return Key{Name: "down", Raw: raw}
	case "C":
		return Key{Name: "right", Raw: raw}
	case "D":
		return Key{Name: "left", Raw: raw}
	case "H", "1~":
		return Key{Name: "home", Raw: raw}
	case "F", "4~":
		return Key{Name: "end", Raw: raw}
	case "Z":
		return Key{Name: "backtab", Raw: raw}
	case "3;5~":
		return Key{Name: "ctrl+delete", Raw: raw}
	case "3;3~":
		return Key{Name: "alt+delete", Raw: raw}
	case "3~":
		return Key{Name: "delete", Raw: raw}
	case "5~":
		return Key{Name: "pgup", Raw: raw}
	case "6~":
		return Key{Name: "pgdn", Raw: raw}
	case "1;5C":
		return Key{Name: "ctrl+right", Raw: raw}
	case "1;5D":
		return Key{Name: "ctrl+left", Raw: raw}
	case "1;3C":
		return Key{Name: "alt+right", Raw: raw}
	case "1;3D":
		return Key{Name: "alt+left", Raw: raw}
	case "200~":
		return Key{Name: "paste_start", Raw: raw}
	case "201~":
		return Key{Name: "paste_end", Raw: raw}
	case "13;2u", "27;2;13~":
		return Key{Name: "shift+enter", Raw: raw}
	case "13;3u", "27;3;13~":
		return Key{Name: "alt+enter", Raw: raw}
	case "79;6u", "111;6u":
		return Key{Name: "ctrl+shift+o", Raw: raw}
	case "73;6u", "105;6u":
		return Key{Name: "ctrl+shift+i", Raw: raw}
	default:
		return Key{Name: "csi:" + body, Raw: raw}
	}
}

func decodeSS3(seq []byte) Key {
	raw := append([]byte(nil), seq...)
	switch seq[2] {
	case 'A':
		return Key{Name: "up", Raw: raw}
	case 'B':
		return Key{Name: "down", Raw: raw}
	case 'C':
		return Key{Name: "right", Raw: raw}
	case 'D':
		return Key{Name: "left", Raw: raw}
	case 'H':
		return Key{Name: "home", Raw: raw}
	case 'F':
		return Key{Name: "end", Raw: raw}
	default:
		return Key{Name: "ss3:" + string(seq[2]), Raw: raw}
	}
}
