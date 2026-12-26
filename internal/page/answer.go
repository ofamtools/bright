package page

import (
	"time"

	"bright/internal/domain"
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

// Each runs an action on every record: it asks for values and for a yes once, for all. The
// page then receives an Outcome.
type Each struct {
	Action  string
	Records []domain.Record
}

func (Each) effect() {}

// Outcome is what an action did to each record.
type Outcome struct {
	Action, Title string
	Did           []Did
}

func (Outcome) intent() {}

type Did struct {
	Ref domain.Ref
	Err error
}

// Asking tells the Result page that the form of an action opens on it.
type Asking struct {
	Answer Answer // the action, without an answer yet
	Fields int
	Over   bool // it is for rows of the list, which stays
}

func (Asking) intent() {}

// Dialogs is an optional Snapshot capability: whether a form, list or question is open over
// the page.
type Dialogs interface{ DialogOpen() bool }
