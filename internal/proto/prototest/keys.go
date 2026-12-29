package prototest

import (
	"math/rand"
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/keymap"
)

// rawKeys are the bytes a terminal sends for each named key.
var rawKeys = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"home": "\x1b[H", "end": "\x1b[F", "pgup": "\x1b[5~", "pgdn": "\x1b[6~",
	"enter": "\r", "shift+enter": "\x1b[13;2u", "alt+enter": "\x1b\r",
	"esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z", "space": " ",
	"backspace": "\x7f", "alt+backspace": "\x1b\x7f", "delete": "\x1b[3~",
	"ctrl+left": "\x1b[1;5D", "ctrl+right": "\x1b[1;5C", "alt+left": "\x1b[1;3D", "alt+right": "\x1b[1;3C",
	"ctrl+_": "\x1f",
}

var streamKeys = func() []string {
	var names []string
	for name := range rawKeys {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, r := range "abcdefghklnoprstuvwxyz" {
		names = append(names, "ctrl+"+string(r))
	}
	// Repeats weight the stream towards the keys components react to most.
	for range 4 {
		names = append(names, "up", "down", "left", "right", "enter", "esc", "tab", "backtab", "backspace", "space")
	}
	return names
}()

const streamRunes = "abcdefghijklmnopqrstuvwxyzABCGHJKLNRX0123456789/?:;[]{}<>+-=_.,!@#$%&*()'\"\\|~é界🙂"

// known reports whether name is a key a terminal can send.
func known(name string) bool {
	if _, ok := rawKeys[name]; ok {
		return true
	}
	if utf8.RuneCountInString(name) == 1 {
		return true
	}
	rest, ok := strings.CutPrefix(name, "ctrl+")
	return ok && len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z' && !strings.Contains("gijm", rest)
}

func key(name string) keymap.Key {
	raw, ok := rawKeys[name]
	if !ok {
		raw = name
		if rest, ctrl := strings.CutPrefix(name, "ctrl+"); ctrl {
			raw = string(rune(rest[0] - 'a' + 1))
		}
	}
	return keymap.DecodeKeys([]byte(raw))[0]
}

func randomKey(rng *rand.Rand) keymap.Key {
	if rng.Intn(2) == 0 {
		runes := []rune(streamRunes)
		return key(string(runes[rng.Intn(len(runes))]))
	}
	return key(streamKeys[rng.Intn(len(streamKeys))])
}

// hintKeys expands a Hint.Key into the key sequences it advertises. Free text
// such as "type" stands for typing a letter.
func hintKeys(hint string) [][]string {
	alternatives := strings.Split(hint, "/")
	if strings.TrimSpace(hint) == "/" {
		alternatives = []string{"/"}
	}
	var out [][]string
	for _, alt := range alternatives {
		seq := strings.Fields(alt)
		if len(seq) > 0 && !slices.ContainsFunc(seq, func(n string) bool { return !known(n) }) {
			out = append(out, seq)
		}
	}
	if len(out) == 0 && strings.HasPrefix(strings.TrimSpace(hint), "type") {
		out = append(out, []string{"a"})
	}
	return out
}
