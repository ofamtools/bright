package page

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Answer is what an action returned, as the shell hands it to the Result page.
type Answer struct {
	Action, Title, About string
	Noun                 string // the noun of the action
	Args                 map[string]any
	Values               []Value // the arguments as people read them
	Message              string
	Warnings             []string
	Data                 any
	At                   time.Time
	Shown                bool // the Result page is in front already
	Asks                 bool // it takes values
	Stay                 bool // it was run for what it does: only the form that asked for it shows this
}

// Value is one filled-in argument of an action.
type Value struct{ Label, Text string }

// Answered tells the Result page that an action has answered.
type Answered struct{ Answer Answer }

func (Answered) intent() {}

// Copy puts a text on the clipboard. What names it in the message.
type Copy struct{ Text, What string }

func (Copy) effect() {}

// NounHomes is an optional Snapshot capability: the page where a noun is worked on, and its
// name. Both are empty for a noun that has only its record page.
type NounHomes interface {
	HomePage(kind string) (id, name string)
}

// Fit is an action that can run on the chosen records.
type Fit struct {
	Action, Title, Label, About, Key string
	Asks                             []string // the values that it asks for first
	Single                           bool     // it runs on one record at a time
	Confirms                         bool     // it asks before it runs
}

// Doing is an optional Snapshot capability: the actions for these records, the most useful
// first.
type Doing interface {
	FitsFor(recs []domain.Record) []Fit
}

// Each runs an action on every record in the background: it asks for values and for a yes
// once, for all. The page receives an Outcome each time one is done.
type Each struct {
	Action  string
	Records []domain.Record
}

func (Each) effect() {}

// StopEach stops the run of an Each after the record that it is at.
type StopEach struct{}

func (StopEach) effect() {}

// Outcome is what an action did to each record, so far when it is still running.
type Outcome struct {
	Action, Title     string
	Did               []Did
	Running, Stopping bool
}

func (Outcome) intent() {}

type Did struct {
	Ref   domain.Ref
	Err   error
	State DidState
}

// DidState is how far an action is with one record.
type DidState int

const (
	DidRun   DidState = iota // it ran, and Err says how that went
	DidWait                  // its turn comes
	DidStart                 // it is running now
	DidSkip                  // the run was stopped before its turn
)

func (d Did) Words() string {
	switch {
	case d.State == DidWait:
		return "waiting"
	case d.State == DidStart:
		return "running"
	case d.State == DidSkip:
		return "not run"
	case d.Err != nil:
		return "✗ " + d.Err.Error()
	}
	return "✓ done"
}

func (d Did) Failed() bool { return d.Err != nil }
func (d Did) Worked() bool { return d.State == DidRun && d.Err == nil }

func (o Outcome) count(is func(Did) bool) int {
	n := 0
	for _, d := range o.Did {
		if is(d) {
			n++
		}
	}
	return n
}

func (o Outcome) Failed() int { return o.count(Did.Failed) }
func (o Outcome) Worked() int { return o.count(Did.Worked) }

// Verdict says how it went, or how far it is.
func (o Outcome) Verdict() string {
	total, good, bad := len(o.Did), o.Worked(), o.Failed()
	switch left := total - good - bad; {
	case o.Running:
		text := fmt.Sprintf("%s: %d of %d done", o.Title, good+bad, total)
		if bad > 0 {
			text += fmt.Sprintf(", %d did not work", bad)
		}
		if o.Stopping {
			text += " · stops after this one"
		}
		return text
	case left > 0 && bad > 0:
		return fmt.Sprintf("%s: stopped, %d of %d done, %d did not work, %d not run", o.Title, good+bad, total, bad, left)
	case left > 0:
		return fmt.Sprintf("%s: stopped, %d of %d done, %d not run", o.Title, good, total, left)
	case bad == 0 && total == 1:
		return o.Title + ": done"
	case bad == 0:
		return fmt.Sprintf("%s: all %d worked", o.Title, total)
	case total == 1:
		return o.Title + ": did not work"
	case good == 0:
		return fmt.Sprintf("%s: none of the %d worked", o.Title, total)
	}
	return fmt.Sprintf("%s: %d of %d worked, %d did not", o.Title, good, total, bad)
}

// Asking tells the Result page that the form of an action opens on it.
type Asking struct {
	Answer Answer // the action, without an answer yet
	Rows   int    // that the fields of the form need
	Over   bool   // it is for rows of the list, which stays
}

func (Asking) intent() {}

// Dialogs is an optional Snapshot capability: whether a form, list or question is open over
// the page.
type Dialogs interface{ DialogOpen() bool }
