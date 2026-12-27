package keymap

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Flags of the kitty keyboard protocol.
const (
	kittyDisambiguate = 1 << iota
	kittyEvents
	kittyAlternates
	kittyAllKeys
	kittyText
)

// Modifiers as terminals report them, less one. Caps lock and num lock follow after these.
const (
	modShift = 1 << iota
	modAlt
	modCtrl
	modSuper
	modHyper
	modMeta
	modLocks = 64 | 128
)

// Protocol is the form in which a program asked for its keys: flags of the kitty keyboard
// protocol, or else a level of xterm's modifyOtherKeys. The zero value is a program that asked
// for nothing.
type Protocol struct {
	Kitty  int
	Modify int
}

// stroke is a key as the kitty protocol numbers it.
type stroke struct {
	code    int
	shifted int // what shift makes of it, if known
	mods    int
	event   string // "", "2" for a repeat, "3" for a release
}

// RawFor returns the bytes that a terminal would send for the key to a program that asked for
// p. It is nil if the program must not see the key.
func (k Key) RawFor(p Protocol) []byte {
	enhanced := p.Kitty&(kittyDisambiguate|kittyAllKeys) != 0
	s, ok := k.stroke()
	release := strings.HasPrefix(k.Name, "release:")
	switch {
	case release && (p.Kitty&kittyEvents == 0 || !enhanced):
		return nil
	case !ok && release:
		return k.Raw
	case !ok, !enhanced && p.Modify == 0:
		return k.LegacyRaw()
	case enhanced:
		return s.kitty(k, p.Kitty)
	}
	return s.modified(k, p.Modify)
}

// NewLine reports whether k is enter with a modifier: a new line in programs that can tell it
// from enter alone.
func (k Key) NewLine() bool {
	s, ok := k.stroke()
	return ok && s.newLine()
}

// stroke is not ok for keys that have one form everywhere: arrows, function keys, the mouse
// and the marks of a paste.
func (k Key) stroke() (stroke, bool) {
	if isEnhancedKeySeq(k.Raw) {
		return parseStroke(string(k.Raw[2:]))
	}
	if len(k.Raw) == 0 || len(k.Raw) > 2 && k.Raw[0] == 0x1b && (k.Raw[1] == '[' || k.Raw[1] == 'O') {
		return stroke{}, false
	}
	return nameStroke(k.Name)
}

func parseStroke(body string) (stroke, bool) {
	var s stroke
	if rest, ok := strings.CutPrefix(strings.TrimSuffix(body, "~"), "27;"); ok && strings.HasSuffix(body, "~") {
		mods, code, _ := strings.Cut(rest, ";")
		s.code, _ = strconv.Atoi(code)
		s.mods, _ = strconv.Atoi(mods)
	} else {
		fields := strings.Split(strings.TrimSuffix(body, "u"), ";")
		codes := strings.Split(fields[0], ":")
		s.code, _ = strconv.Atoi(codes[0])
		if len(codes) > 1 {
			s.shifted, _ = strconv.Atoi(codes[1])
		}
		if len(fields) > 1 {
			mods, event, _ := strings.Cut(fields[1], ":")
			s.mods, _ = strconv.Atoi(mods)
			if event != "1" {
				s.event = event
			}
		}
	}
	s.mods = max(s.mods-1, 0)
	switch {
	case s.code == 57414: // enter of the keypad
		s.code = '\r'
	case s.code == '\n' && s.pressed() != 0:
		s.code = '\r'
	case s.code == '\n':
		s.code, s.mods = 'j', s.mods|modCtrl
	case s.code == '[' && s.pressed() == modCtrl:
		s.code, s.mods = 0x1b, s.mods&^modCtrl
	case s.code < 0x10000 && unicode.IsUpper(rune(s.code)): // modifyOtherKeys names the shifted letter
		s.shifted, s.code = s.code, int(unicode.ToLower(rune(s.code)))
		s.mods |= modShift
	}
	return s, s.code > 0
}

func nameStroke(name string) (stroke, bool) {
	var s stroke
	if name == "backtab" {
		return stroke{code: '\t', mods: modShift}, true
	}
	for _, m := range []struct {
		prefix string
		mod    int
	}{{"ctrl+", modCtrl}, {"alt+", modAlt}, {"super+", modSuper}, {"shift+", modShift}} {
		if rest, ok := strings.CutPrefix(name, m.prefix); ok && rest != "" {
			name, s.mods = rest, s.mods|m.mod
		}
	}
	switch name {
	case "enter":
		s.code = '\r'
	case "tab":
		s.code = '\t'
	case "esc":
		s.code = 0x1b
	case "space":
		s.code = ' '
	case "backspace":
		s.code = 0x7f
	default:
		r, n := utf8.DecodeRuneInString(name)
		if n == 0 || n != len(name) || r == utf8.RuneError {
			return stroke{}, false
		}
		s.code = int(r)
		if unicode.IsUpper(r) {
			s.shifted, s.code, s.mods = s.code, int(unicode.ToLower(r)), s.mods|modShift
		}
	}
	return s, true
}

func (s stroke) newLine() bool { return s.code == '\r' && s.pressed() != 0 && s.event != "3" }

func (s stroke) pressed() int { return s.mods &^ modLocks }

// text is what the key types, or 0.
func (s stroke) text() rune {
	if s.pressed()&^modShift != 0 || s.code < 0x20 || s.code == 0x7f || s.code >= 57344 && s.code <= 63743 {
		return 0
	}
	if s.pressed() == 0 || s.code == ' ' {
		return rune(s.code)
	}
	return rune(s.upper())
}

// upper is the key with shift, or 0 if only the keyboard's layout knows it.
func (s stroke) upper() int {
	if s.shifted != 0 {
		return s.shifted
	}
	if up := int(unicode.ToUpper(rune(s.code))); up != s.code {
		return up
	}
	return 0
}

func (s stroke) kitty(k Key, flags int) []byte {
	text := s.text()
	if flags&kittyAllKeys == 0 {
		plain := s.code == '\r' || s.code == '\t' || s.code == 0x7f
		switch {
		case s.event == "3" && plain:
			return nil // so that a program that dies does not leave a shell with odd input
		case s.event == "3":
		case plain && s.pressed() == 0:
			return []byte{byte(s.code)}
		case text != 0:
			return []byte(string(text))
		}
	}
	out := "\x1b[" + strconv.Itoa(s.code)
	if up := s.upper(); flags&kittyAlternates != 0 && s.mods&modShift != 0 && up != 0 {
		out += ":" + strconv.Itoa(up)
	}
	event := s.event
	if flags&kittyEvents == 0 {
		event = ""
	}
	typed := flags&kittyText != 0 && text != 0 && event != "3"
	if s.mods != 0 || event != "" || typed {
		out += ";" + strconv.Itoa(s.mods+1)
	}
	if event != "" {
		out += ":" + event
	}
	if typed {
		out += ";" + strconv.Itoa(int(text))
	}
	return []byte(out + "u")
}

// modified writes the key for modifyOtherKeys. Level 1 leaves out the keys that always had a
// form of their own, such as ctrl with a letter; level 2 leaves out none.
func (s stroke) modified(k Key, level int) []byte {
	mods := s.pressed()
	if text := s.text(); text != 0 {
		return []byte(string(text))
	}
	switch {
	case mods == 0, s.code == '\t' && mods == modShift:
		return k.LegacyRaw()
	case level == 1 && (mods == modAlt || mods == modCtrl && (s.code >= 'a' && s.code <= 'z' || strings.ContainsRune(`[\]^_@ `, rune(s.code)))):
		return k.LegacyRaw()
	}
	code := s.code
	if up := s.upper(); mods&modShift != 0 && up != 0 {
		code = up
	}
	return []byte("\x1b[27;" + strconv.Itoa(mods+1) + ";" + strconv.Itoa(code) + "~")
}
