package page

import "time"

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
