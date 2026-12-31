// Package cycles is how pages go to their next or previous tab or view. The keys that do this are
// the same on every page, so a page only says what they send to it.
package cycles

import (
	"strings"

	"ofam.dev/mabuchii/internal/page"
)

// What a page can have that goes round, one after the other.
const (
	Subtab = "subtab"
	View   = "view"
	Split  = "split"
)

// Cycle is what sends a page on and back through one sort of thing, while its guard holds.
type Cycle struct {
	of, when   string
	next, back page.Intent
}

// Stepping is a cycle that sends one command, with N 1 or -1.
func Stepping(of, command string) Cycle {
	return SteppingWhen(of, "", command)
}

// SteppingWhen is a guarded cycle that sends one command, with N 1 or -1, while when holds.
func SteppingWhen(of, when, command string) Cycle {
	return Cycle{of: of, when: when, next: page.Command{Name: command, N: 1}, back: page.Command{Name: command, N: -1}}
}

// Naming is a cycle that sends one command, with "next" or "prev".
func Naming(of, command string) Cycle {
	return Cycle{of: of, next: page.Command{Name: command, Arg: "next"}, back: page.Command{Name: command, Arg: "prev"}}
}

// Pair is a cycle with a command for each way.
func Pair(of, when, next, back string) Cycle {
	return Cycle{of: of, when: when, next: page.Command{Name: next}, back: page.Command{Name: back}}
}

// Columns is a cycle on a page where h and l go from one to the next.
func Columns(of string) Cycle {
	return Cycle{of: of, next: page.Column{Step: 1}, back: page.Column{Step: -1}}
}

// All is for page.Spec: it finds what sends the page on and back. The first cycle of a sort whose
// guard holds counts, and without one both are nil.
func All(all ...Cycle) func(of string, holds func(when string) bool) (next, back page.Intent) {
	return func(of string, holds func(when string) bool) (next, back page.Intent) {
		for _, c := range all {
			if c.of == of && holds(c.when) {
				return c.next, c.back
			}
		}
		return nil, nil
	}
}

// Next is what sends a page to its next tab or view, or to the one before when step is below 0.
// It is nil when the page has none now.
func Next(spec page.Spec, of string, step int, holds func(when string) bool) page.Intent {
	if spec.Cycles == nil {
		return nil
	}
	next, back := spec.Cycles(of, holds)
	if step < 0 {
		return back
	}
	return next
}

// Step is the way that "next", "prev" or nothing goes.
func Step(to string) int {
	if strings.EqualFold(to, "prev") {
		return -1
	}
	return 1
}
