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

// Pressed is the name of the key and the character that it types, or 0.
func (k Key) Pressed() (name string, char rune) { return k.Name, k.Rune }

// Terminal keyboard protocol enable/disable escape sequences.
// Enable requests xterm modifyOtherKeys mode 2 and Kitty keyboard protocol
// flag 1 (disambiguate escape codes) so Shift+Enter, Alt+Enter, and other
// modified keys arrive as unambiguous CSI sequences across Ghostty, Kitty,
// WezTerm, Alacritty, iTerm2, xterm, and tmux (with extended-keys).
const (
	KeyboardProtocolEnable  = "\x1b[>4;2m\x1b[>1u"
	KeyboardProtocolDisable = "\x1b[<u\x1b[>4;0m"
)

// IsMouse reports whether k is a decoded mouse event.
func (k Key) IsMouse() bool { return k.Mouse.Kind != MouseNone }

// LegacyRaw returns bytes suitable for forwarding to a child PTY running in
// legacy keyboard mode (Kitty level 0). Keys decoded from Kitty CSI-u or xterm
// modifyOtherKeys that have standard legacy encodings (Esc, Enter, Shift+Enter, Tab,
// Shift+Tab, Backspace, Ctrl+A..Z, Alt+key) are translated back to legacy VT
// bytes (matching what legacy-mode PTYs received before enhanced keyboard
// protocol enablement, so shells never print raw ";2u" fragments), key-release
// events return nil, and all other sequences pass through verbatim.
func (k Key) LegacyRaw() []byte {
	if strings.HasPrefix(k.Name, "release:") {
		return nil
	}
	if !isEnhancedKeySeq(k.Raw) {
		return k.Raw
	}
	switch k.Name {
	case "esc", "ctrl+[":
		return []byte{0x1b}
	case "enter", "shift+enter":
		return []byte{'\r'}
	case "tab":
		return []byte{'\t'}
	case "backtab":
		return []byte("\x1b[Z")
	case "backspace":
		return []byte{0x7f}
	case "space", "shift+space":
		return []byte{' '}
	case "ctrl+space":
		return []byte{0x00}
	case `ctrl+\`:
		return []byte{0x1c}
	case "ctrl+]":
		return []byte{0x1d}
	case "ctrl+^":
		return []byte{0x1e}
	case "ctrl+_":
		return []byte{0x1f}
	case "alt+enter":
		return []byte{0x1b, '\r'}
	case "alt+backspace":
		return []byte{0x1b, 0x7f}
	}
	if rest, ok := strings.CutPrefix(k.Name, "ctrl+"); ok && len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z' {
		return []byte{byte(rest[0] - 'a' + 1)}
	}
	if rest, ok := strings.CutPrefix(k.Name, "alt+"); ok {
		r, sz := utf8.DecodeRuneInString(rest)
		if r != utf8.RuneError && sz == len(rest) && r >= 0x20 {
			return append([]byte{0x1b}, []byte(rest)...)
		}
	}
	if k.Rune != 0 {
		return []byte(string(k.Rune))
	}
	return k.Raw
}

func isEnhancedKeySeq(raw []byte) bool {
	if len(raw) < 4 || raw[0] != 0x1b || raw[1] != '[' {
		return false
	}
	last := raw[len(raw)-1]
	if last == 'u' {
		return true
	}
	return last == '~' && len(raw) >= 7 && raw[2] == '2' && raw[3] == '7' && raw[4] == ';'
}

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
		case 0x00:
			out = append(out, Key{Name: "ctrl+space", Raw: []byte{b}})
			i++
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
		case 0x1c:
			out = append(out, Key{Name: `ctrl+\`, Raw: []byte{b}})
			i++
		case 0x1d:
			out = append(out, Key{Name: "ctrl+]", Raw: []byte{b}})
			i++
		case 0x1e:
			out = append(out, Key{Name: "ctrl+^", Raw: []byte{b}})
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
	case "2~", "57348u":
		return Key{Name: "insert", Raw: raw}
	case "3~":
		return Key{Name: "delete", Raw: raw}
	case "5~":
		return Key{Name: "pgup", Raw: raw}
	case "6~":
		return Key{Name: "pgdn", Raw: raw}
	case "11~", "1P":
		return Key{Name: "f1", Raw: raw}
	case "12~", "1Q":
		return Key{Name: "f2", Raw: raw}
	case "13~", "1R":
		return Key{Name: "f3", Raw: raw}
	case "14~", "1S":
		return Key{Name: "f4", Raw: raw}
	case "15~":
		return Key{Name: "f5", Raw: raw}
	case "17~":
		return Key{Name: "f6", Raw: raw}
	case "18~":
		return Key{Name: "f7", Raw: raw}
	case "19~":
		return Key{Name: "f8", Raw: raw}
	case "20~":
		return Key{Name: "f9", Raw: raw}
	case "21~":
		return Key{Name: "f10", Raw: raw}
	case "23~":
		return Key{Name: "f11", Raw: raw}
	case "24~":
		return Key{Name: "f12", Raw: raw}
	case "25~", "1;2P", "57376u":
		return Key{Name: "f13", Raw: raw}
	case "26~", "1;2Q", "57377u":
		return Key{Name: "f14", Raw: raw}
	case "28~", "1;2R", "57378u":
		return Key{Name: "f15", Raw: raw}
	case "29~", "1;2S", "57379u":
		return Key{Name: "f16", Raw: raw}
	case "31~", "57380u":
		return Key{Name: "f17", Raw: raw}
	case "32~", "57381u":
		return Key{Name: "f18", Raw: raw}
	case "33~", "57382u":
		return Key{Name: "f19", Raw: raw}
	case "34~", "57383u":
		return Key{Name: "f20", Raw: raw}
	case "1;5C":
		return Key{Name: "ctrl+right", Raw: raw}
	case "1;5D":
		return Key{Name: "ctrl+left", Raw: raw}
	case "1;3C":
		return Key{Name: "alt+right", Raw: raw}
	case "1;3D":
		return Key{Name: "alt+left", Raw: raw}
	case "I":
		return Key{Name: "focus_in", Raw: raw}
	case "O":
		return Key{Name: "focus_out", Raw: raw}
	case "200~":
		return Key{Name: "paste_start", Raw: raw}
	case "201~":
		return Key{Name: "paste_end", Raw: raw}
	case "13;2u", "27;2;13~", "10;2u", "27;2;10~":
		return Key{Name: "shift+enter", Raw: raw}
	case "13;3u", "27;3;13~", "10;3u", "27;3;10~":
		return Key{Name: "alt+enter", Raw: raw}
	case "9;2u", "27;2;9~":
		return Key{Name: "backtab", Raw: raw}
	case "79;6u", "111;6u":
		return Key{Name: "ctrl+shift+o", Raw: raw}
	case "73;6u", "105;6u":
		return Key{Name: "ctrl+shift+i", Raw: raw}
	default:
		if k, ok := decodeSGRMouse(body, raw); ok {
			return k
		}
		if k, ok := decodeKittyCSI(body, raw); ok {
			return k
		}
		if k, ok := decodeModifiedCSI(body, raw); ok {
			return k
		}
		return Key{Name: "csi:" + body, Raw: raw}
	}
}

// formatModKey prefixes keyName with canonical modifier order from an xterm/Kitty
// modifier parameter (1-based bitmask: bit0=shift, bit1=alt, bit2=ctrl, bit3=super;
// lock bits like CapsLock=64 / NumLock=128 are ignored).
func formatModKey(modParam int, keyName string) string {
	mask := (modParam - 1) & 0x0f
	if mask <= 0 {
		return keyName
	}
	if mask == 1 && keyName == "tab" {
		return "backtab"
	}
	var parts []string
	if mask&4 != 0 {
		parts = append(parts, "ctrl")
	}
	if mask&2 != 0 {
		parts = append(parts, "alt")
	}
	if mask&8 != 0 {
		parts = append(parts, "super")
	}
	if mask&1 != 0 {
		parts = append(parts, "shift")
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+")
}

func keyNameForCodepoint(cp int) (string, rune) {
	switch cp {
	case 9:
		return "tab", 0
	case 13, 57414: // Enter and Kitty KP_ENTER
		return "enter", 0
	case 27:
		return "esc", 0
	case 32:
		return "space", ' '
	case 127, 8:
		return "backspace", 0
	case 57348:
		return "insert", 0
	case 57349:
		return "delete", 0
	case 57350:
		return "left", 0
	case 57351:
		return "right", 0
	case 57352:
		return "up", 0
	case 57353:
		return "down", 0
	case 57354:
		return "pgup", 0
	case 57355:
		return "pgdn", 0
	case 57356:
		return "home", 0
	case 57357:
		return "end", 0
	}
	if cp >= 57364 && cp <= 57398 { // Kitty F1..F35
		return fmt.Sprintf("f%d", cp-57363), 0
	}
	if cp >= 57399 && cp <= 57408 { // Kitty KP_0..KP_9
		return fmt.Sprintf("kp%d", cp-57399), 0
	}
	if cp >= 'A' && cp <= 'Z' {
		return string(rune(cp + ('a' - 'A'))), rune(cp)
	}
	if cp >= 0x20 && cp <= 0x10FFFF && utf8.ValidRune(rune(cp)) {
		return string(rune(cp)), rune(cp)
	}
	return "", 0
}

// decodeKittyCSI decodes Kitty Keyboard Protocol CSI u sequences used by Ghostty/Kitty/WezTerm:
// `CSI <codepoint>[:shifted][:base][;<mod>[:event]]u`
func decodeKittyCSI(body string, raw []byte) (Key, bool) {
	if len(body) < 2 || body[len(body)-1] != 'u' {
		return Key{}, false
	}
	inner := body[:len(body)-1]
	cpPart, modPart, hasMod := strings.Cut(inner, ";")
	cpStr, cpRest, _ := strings.Cut(cpPart, ":")
	shiftedStr, _, _ := strings.Cut(cpRest, ":")
	cp, err := strconv.Atoi(cpStr)
	if err != nil || cp <= 0 {
		return Key{}, false
	}
	mod := 1
	release := false
	if hasMod && modPart != "" {
		mStr, evStr, _ := strings.Cut(modPart, ":")
		if m, merr := strconv.Atoi(mStr); merr == nil && m >= 1 {
			mod = m
		}
		release = evStr == "3"
	}
	mask := (mod - 1) & 0x0f
	var name string
	var r rune
	if cp == 10 {
		if mask != 0 {
			name = "enter"
		} else {
			name = "ctrl+j"
		}
	} else {
		name, r = keyNameForCodepoint(cp)
	}
	if name == "" {
		return Key{}, false
	}
	full := formatModKey(mod, name)
	if mask == 4 && cp == '[' {
		full = "esc"
	}
	if mask == 5 && (cp == '_' || shiftedStr == "95") {
		full = "ctrl+_"
	}
	if mask != 0 && !(mask == 1 && cp == 32) {
		r = 0
	}
	if release {
		return Key{Name: "release:" + full, Raw: raw}, true
	}
	return Key{Name: full, Rune: r, Raw: raw}, true
}

// decodeModifiedCSI decodes xterm modifyOtherKeys (`27;<mod>;<cp>~`), modified tilde keys
// (`<num>;<mod>~`), and modified arrows/Home/End/F1..F4 (`1;<mod>[ABCDHFPQRS]`).
func decodeModifiedCSI(body string, raw []byte) (Key, bool) {
	if len(body) < 3 {
		return Key{}, false
	}
	final := body[len(body)-1]
	params := strings.Split(body[:len(body)-1], ";")
	if final == '~' {
		if len(params) == 3 && params[0] == "27" {
			mod, err1 := strconv.Atoi(params[1])
			cp, err2 := strconv.Atoi(params[2])
			if err1 == nil && err2 == nil {
				mask := (mod - 1) & 0x0f
				var name string
				var r rune
				if cp == 10 {
					if mask != 0 {
						name = "enter"
					} else {
						name = "ctrl+j"
					}
				} else {
					name, r = keyNameForCodepoint(cp)
				}
				if name != "" {
					if mask != 0 && !(mask == 1 && cp == 32) {
						r = 0
					}
					full := formatModKey(mod, name)
					if mask == 4 && cp == '[' {
						full = "esc"
					}
					if mask == 5 && cp == '_' {
						full = "ctrl+_"
					}
					return Key{Name: full, Rune: r, Raw: raw}, true
				}
			}
			return Key{}, false
		}
		if len(params) == 2 {
			num, err1 := strconv.Atoi(params[0])
			mod, err2 := strconv.Atoi(params[1])
			if err1 != nil || err2 != nil {
				return Key{}, false
			}
			base := tildeKeyName(num)
			if base == "" {
				return Key{}, false
			}
			return Key{Name: formatModKey(mod, base), Raw: raw}, true
		}
		return Key{}, false
	}
	if len(params) == 2 && params[0] == "1" {
		mod, err := strconv.Atoi(params[1])
		if err != nil {
			return Key{}, false
		}
		var base string
		switch final {
		case 'A':
			base = "up"
		case 'B':
			base = "down"
		case 'C':
			base = "right"
		case 'D':
			base = "left"
		case 'H':
			base = "home"
		case 'F':
			base = "end"
		case 'P':
			base = "f1"
		case 'Q':
			base = "f2"
		case 'R':
			base = "f3"
		case 'S':
			base = "f4"
		default:
			return Key{}, false
		}
		return Key{Name: formatModKey(mod, base), Raw: raw}, true
	}
	return Key{}, false
}

func tildeKeyName(n int) string {
	switch n {
	case 1, 7:
		return "home"
	case 2:
		return "insert"
	case 3:
		return "delete"
	case 4, 8:
		return "end"
	case 5:
		return "pgup"
	case 6:
		return "pgdn"
	case 11:
		return "f1"
	case 12:
		return "f2"
	case 13:
		return "f3"
	case 14:
		return "f4"
	case 15:
		return "f5"
	case 17:
		return "f6"
	case 18:
		return "f7"
	case 19:
		return "f8"
	case 20:
		return "f9"
	case 21:
		return "f10"
	case 23:
		return "f11"
	case 24:
		return "f12"
	case 25:
		return "f13"
	case 26:
		return "f14"
	case 28:
		return "f15"
	case 29:
		return "f16"
	case 31:
		return "f17"
	case 32:
		return "f18"
	case 33:
		return "f19"
	case 34:
		return "f20"
	default:
		return ""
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
	case 'P':
		return Key{Name: "f1", Raw: raw}
	case 'Q':
		return Key{Name: "f2", Raw: raw}
	case 'R':
		return Key{Name: "f3", Raw: raw}
	case 'S':
		return Key{Name: "f4", Raw: raw}
	default:
		return Key{Name: "ss3:" + string(seq[2]), Raw: raw}
	}
}
