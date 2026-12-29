// Package keys holds a screen's key bindings as data. The hint bar, the help
// screen, the command palette and the key dispatch all read the same list, so
// none of them can promise a key that does nothing.
package keys

import (
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
)

// Bind is one binding: its keys, what it does, and when it works.
type Bind struct {
	// Keys holds canonical key names; alternatives are joined with "/".
	Keys string
	// Hint replaces Keys in the hint bar, for a pair shown as one hint ("j/k").
	Hint string
	// Label is the short name for the hint bar.
	Label string
	// Desc is the long name for help and the palette. Empty means Label.
	Desc string
	// Group is the heading in the help screen.
	Group string
	// Quiet keeps a working key out of the hint bar. Help still lists it.
	Quiet bool
	// When says whether the key works now. Nil means always.
	When func() bool
	// Do runs the action.
	Do func()
	// Text makes this the binding that takes typed text; Keys is then free text.
	Text func(k keymap.Key)
}

// Works reports whether b can be used now.
func Works(b Bind) bool { return b.When == nil || b.When() }

// Name is the long name of b.
func Name(b Bind) string {
	if b.Desc != "" {
		return b.Desc
	}
	return b.Label
}

func alternatives(keys string) []string {
	if keys == "/" {
		return []string{"/"}
	}
	return strings.Split(keys, "/")
}

func has(b Bind, name string) bool {
	if b.Text != nil {
		return false
	}
	for _, alt := range alternatives(b.Keys) {
		if alt == name {
			return true
		}
	}
	return false
}

// Move is the set of row motions. The hint bar shows them as one "j/k" hint
// with the given label.
func Move(group, label string, when func() bool, step func(d int)) []Bind {
	far := 1 << 20
	return []Bind{
		{Keys: "j/down", Hint: "j/k", Label: label, Desc: "Next row", Group: group, When: when, Do: func() { step(1) }},
		{Keys: "k/up", Desc: "Previous row", Group: group, Quiet: true, When: when, Do: func() { step(-1) }},
		{Keys: "pgdn", Desc: "Page down", Group: group, Quiet: true, When: when, Do: func() { step(8) }},
		{Keys: "pgup", Desc: "Page up", Group: group, Quiet: true, When: when, Do: func() { step(-8) }},
		{Keys: "g/home", Desc: "First row", Group: group, Quiet: true, When: when, Do: func() { step(-far) }},
		{Keys: "G/end", Desc: "Last row", Group: group, Quiet: true, When: when, Do: func() { step(far) }},
	}
}
