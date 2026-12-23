package page

import "bright/internal/domain"

// Effect is a request to the shell, which carries them out in order.
type Effect interface{ effect() }

// Run executes a catalog action. The page then receives Finished.
type Run struct {
	Action string
	Args   map[string]any
}

// Mode switches between insert and normal.
type Mode struct{ Insert bool }

// Status shows a message in the bottom bar.
type Status struct {
	Text  string
	IsErr bool
}

// Open shows a record. Missing, if set, creates the record when it does not exist yet.
type Open struct {
	Ref     domain.Ref
	Missing map[string]any
}

// GoTo switches to the page with this ID.
type GoTo struct{ Page string }

// Close closes the modal.
type Close struct{}

// Form opens a record for editing. Without a record it opens nothing.
type Form struct{ Record domain.Record }

// Pick opens a picker, then runs Action with the chosen ID as Arg. Create is the noun that
// typing a new title creates.
type Pick struct {
	Title, Hint string
	Choices     []Choice
	Create      string
	Action, Arg string
}

// Choice is one row of a Pick. Color is the name of a semantic colour.
type Choice struct{ ID, Label, Detail, Badge, Color string }

func (Run) effect()    {}
func (Mode) effect()   {}
func (Status) effect() {}
func (Open) effect()   {}
func (GoTo) effect()   {}
func (Close) effect()  {}
func (Form) effect()   {}
func (Pick) effect()   {}
