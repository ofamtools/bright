package page

import "strings"

// CommandKeys is an optional Snapshot capability: the live keys that send a page its commands
// and move the focus. A page's own keys are not actions, so KeyFor cannot name them.
type CommandKeys interface {
	CommandKeys(pageID, command string, step int) []string
	MotionKey(unit string, delta int) string
}

// CommandKey is the live key that sends pageID the command, or "" when unbound. A snapshot
// without a live keymap gives fallback.
func CommandKey(s Snapshot, pageID, command string, step int, fallback string) string {
	ck, ok := s.(CommandKeys)
	if !ok {
		return fallback
	}
	if keys := ck.CommandKeys(pageID, command, step); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// OtherCommandKey is the last of the live keys of a command that has more than one.
func OtherCommandKey(s Snapshot, pageID, command string, step int, fallback string) string {
	ck, ok := s.(CommandKeys)
	if !ok {
		return fallback
	}
	if keys := ck.CommandKeys(pageID, command, step); len(keys) > 0 {
		return keys[len(keys)-1]
	}
	return ""
}

// MotionKey is the live key that moves the focus by delta of unit, or "" when unbound.
func MotionKey(s Snapshot, unit string, delta int, fallback string) string {
	ck, ok := s.(CommandKeys)
	if !ok {
		return fallback
	}
	// A chord of one letter twice reads as one word: "g g" is "gg".
	key := ck.MotionKey(unit, delta)
	if a, b, chord := strings.Cut(key, " "); chord && a == b {
		return a + b
	}
	return key
}

// ActionKey is the live normal-mode key of action, or "" when unbound.
func ActionKey(s Snapshot, action, fallback string) string {
	if _, ok := s.(CommandKeys); !ok {
		return fallback
	}
	return KeyFor(s, action)
}

// ActionKeyIn is the live key of action in mode, or "" when unbound. A snapshot without a
// live keymap gives fallback.
func ActionKeyIn(s Snapshot, action, mode, fallback string) string {
	if _, ok := s.(KeyLookup); !ok {
		return fallback
	}
	return KeyForMode(s, action, mode)
}

// PageKeyOr is the live key sequence that opens pageID, or "" when unbound. A snapshot
// without a live keymap gives fallback.
func PageKeyOr(s Snapshot, pageID, fallback string) string {
	if _, ok := s.(KeyLookup); !ok {
		return fallback
	}
	return PageKey(s, pageID)
}

// JoinKeys joins the keys that are bound with sep.
func JoinKeys(sep string, keys ...string) string {
	bound := make([]string, 0, len(keys))
	for _, k := range keys {
		if k != "" {
			bound = append(bound, k)
		}
	}
	return strings.Join(bound, sep)
}

// Hint is "keys label" with the keys joined by "/", or "" when none of them is bound.
func Hint(label string, keys ...string) string { return HintWith("/", label, keys...) }

// HintWith is Hint with the keys joined by sep.
func HintWith(sep, label string, keys ...string) string {
	joined := JoinKeys(sep, keys...)
	if joined == "" {
		return ""
	}
	return joined + " " + label
}

// WinPrefix begins the shell window-focus chords (ctrl+w h/j/k/l/w).
const WinPrefix = "ctrl+w"

// WinKey formats a shell window-focus chord such as "ctrl+w h".
func WinKey(sub string) string {
	if sub == "" {
		return WinPrefix
	}
	return WinPrefix + " " + sub
}

// JoinHints joins the hints that are not empty into one strip.
func JoinHints(parts ...string) string { return JoinKeys(" · ", parts...) }
