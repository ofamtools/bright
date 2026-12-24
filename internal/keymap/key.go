package keymap

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MouseKind identifies the type of terminal mouse event decoded from SGR/X10 input.
type MouseKind uint8

const (
	MouseNone MouseKind = iota
	MousePress
	MouseRelease
	MouseWheelUp
	MouseWheelDown
)

// MouseEvent is an immutable decoded terminal mouse event in 0-based cell coordinates.
type MouseEvent struct {
	Kind   MouseKind
	Button int // 0=left, 1=middle, 2=right
	X      int // 0-based column
	Y      int // 0-based row
	Shift  bool
	Alt    bool
	Ctrl   bool
}

// Key is an immutable decoded terminal key or mouse event.
type Key struct {
	Name  string     // canonical name: "a", "enter", "esc", "ctrl+a", "mouse:left", etc.
	Rune  rune       // non-zero for printable character input
	Raw   []byte     // exact raw bytes for zero-latency PTY passthrough
	Mouse MouseEvent // non-zero Kind for mouse events
}

// IsMouse reports whether k is a decoded mouse event.
func (k Key) IsMouse() bool { return k.Mouse.Kind != MouseNone }

// MouseClick builds a left-click Key event at 0-based cell coordinates (x, y).
func MouseClick(x, y int) Key {
	raw := []byte(fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1))
	return Key{
		Name:  "mouse:left",
		Raw:   raw,
		Mouse: MouseEvent{Kind: MousePress, Button: 0, X: x, Y: y},
	}
}

// MouseWheel builds a mouse wheel scroll Key event at 0-based cell coordinates (x, y).
func MouseWheel(x, y int, up bool) Key {
	cb := 65
	kind := MouseWheelDown
	name := "mouse:wheel_down"
	if up {
		cb = 64
		kind = MouseWheelUp
		name = "mouse:wheel_up"
	}
	raw := []byte(fmt.Sprintf("\x1b[<%d;%d;%dM", cb, x+1, y+1))
	return Key{
		Name:  name,
		Raw:   raw,
		Mouse: MouseEvent{Kind: kind, X: x, Y: y},
	}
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
				// Legacy X10 mouse sequence: ESC [ M Cb Cx Cy (6 bytes total).
				if i+2 < len(buf) && buf[i+2] == 'M' {
					if i+5 < len(buf) {
						seq := buf[i : i+6]
						out = append(out, decodeX10Mouse(seq))
						i += 6
						continue
					}
					break
				}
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
		if k, ok := decodeSGRMouse(body, raw); ok {
			return k
		}
		return Key{Name: "csi:" + body, Raw: raw}
	}
}

// decodeSGRMouse parses SGR 1006 mouse events: "<Cb;Cx;CyM" (press/wheel) or "<Cb;Cx;Cym" (release).
func decodeSGRMouse(body string, raw []byte) (Key, bool) {
	if len(body) < 6 || body[0] != '<' {
		return Key{}, false
	}
	final := body[len(body)-1]
	if final != 'M' && final != 'm' {
		return Key{}, false
	}
	parts := strings.Split(body[1:len(body)-1], ";")
	if len(parts) != 3 {
		return Key{}, false
	}
	cb, err1 := strconv.Atoi(parts[0])
	cx, err2 := strconv.Atoi(parts[1])
	cy, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return Key{}, false
	}
	x := max(0, cx-1)
	y := max(0, cy-1)
	ev := MouseEvent{
		X:     x,
		Y:     y,
		Shift: cb&4 != 0,
		Alt:   cb&8 != 0,
		Ctrl:  cb&16 != 0,
	}
	if cb&64 != 0 {
		if cb&1 == 0 {
			ev.Kind = MouseWheelUp
			return Key{Name: "mouse:wheel_up", Raw: raw, Mouse: ev}, true
		}
		ev.Kind = MouseWheelDown
		return Key{Name: "mouse:wheel_down", Raw: raw, Mouse: ev}, true
	}
	ev.Button = cb & 3
	if final == 'm' {
		ev.Kind = MouseRelease
		return Key{Name: "mouse:release", Raw: raw, Mouse: ev}, true
	}
	if cb&32 != 0 {
		// Motion drag event (ignored cleanly as release-equivalent no-op for click focus).
		ev.Kind = MouseRelease
		return Key{Name: "mouse:motion", Raw: raw, Mouse: ev}, true
	}
	ev.Kind = MousePress
	return Key{Name: mouseButtonName(ev.Button), Raw: raw, Mouse: ev}, true
}

func decodeX10Mouse(seq []byte) Key {
	raw := append([]byte(nil), seq...)
	cb := int(seq[3]) - 32
	x := max(0, int(seq[4])-33)
	y := max(0, int(seq[5])-33)
	ev := MouseEvent{
		X:     x,
		Y:     y,
		Shift: cb&4 != 0,
		Alt:   cb&8 != 0,
		Ctrl:  cb&16 != 0,
	}
	if cb&64 != 0 {
		if cb&1 == 0 {
			ev.Kind = MouseWheelUp
			return Key{Name: "mouse:wheel_up", Raw: raw, Mouse: ev}
		}
		ev.Kind = MouseWheelDown
		return Key{Name: "mouse:wheel_down", Raw: raw, Mouse: ev}
	}
	btn := cb & 3
	if btn == 3 {
		ev.Kind = MouseRelease
		return Key{Name: "mouse:release", Raw: raw, Mouse: ev}
	}
	ev.Button = btn
	ev.Kind = MousePress
	return Key{Name: mouseButtonName(btn), Raw: raw, Mouse: ev}
}

func mouseButtonName(btn int) string {
	switch btn {
	case 0:
		return "mouse:left"
	case 1:
		return "mouse:middle"
	case 2:
		return "mouse:right"
	default:
		return "mouse:other"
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
