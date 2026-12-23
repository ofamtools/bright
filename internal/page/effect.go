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

// Follow goes to where a record is worked on, such as the Feed for a pane. Without a record it
// goes nowhere.
type Follow struct{ Record domain.Record }

// OpenDot goes to a linked record. NoHistory skips recording a navigation history entry.
type OpenDot struct {
	Ref       domain.Ref
	NoHistory bool
}

// StepDots moves the focus along the linked records. Zero clears it.
type StepDots struct{ Delta int }

// OpenModal opens a modal and shows it the record.
type OpenModal struct {
	Kind   string
	Record domain.Record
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

// Ask opens the form of a catalog action with Args filled in.
type Ask struct {
	Action string
	Args   map[string]any
}

// Undo reverts one Field of change set Seq of a record, or with All the whole set. The page
// then receives Undone.
type Undo struct {
	Ref   domain.Ref
	Seq   int64
	Field string
	All   bool
}

// Reapply opens the edit form of the changed record with Values filled in, on field Focus.
type Reapply struct {
	Change domain.ChangeSet
	Values map[string]any
	Focus  string
}

// Back returns to the previous page, or shows a record if there is none. When Page is set,
// it switches directly to that page without pushing navigation history.
type Back struct {
	Else domain.Ref
	Page string
}

// UseProfile makes a model profile the one that new prompts run with.
type UseProfile struct{ ID string }

// SaveDraft persists the composer's draft text and history unless pasting.
type SaveDraft struct{}

// SubmitPrompt sends or spawns the composer's prompt.
type SubmitPrompt struct{}

// PickTask opens the Feed composer's task picker.
type PickTask struct{}

// Reply opens the reply box for a thread or prompts a pane.
type Reply struct{ Record domain.Record }

// Attach enters live terminal mode on a running pane.
type Attach struct{ Pane string }

// CopyMode enters terminal copy mode on a pane.
type CopyMode struct {
	Pane         string
	ReturnToCard bool
}

// ScrollPane scrolls a detached pane's scrollback by half or full modal page.
type ScrollPane struct {
	Pane  string
	Delta int
	Full  bool
}

func (Run) effect()          {}
func (Mode) effect()         {}
func (Status) effect()       {}
func (Open) effect()         {}
func (GoTo) effect()         {}
func (Close) effect()        {}
func (Form) effect()         {}
func (Pick) effect()         {}
func (Ask) effect()          {}
func (Undo) effect()         {}
func (Reapply) effect()      {}
func (Back) effect()         {}
func (ShowChange) effect()   {}
func (UseProfile) effect()   {}
func (Follow) effect()       {}
func (OpenDot) effect()      {}
func (StepDots) effect()     {}
func (OpenModal) effect()    {}
func (SaveDraft) effect()    {}
func (SubmitPrompt) effect() {}
func (PickTask) effect()     {}
func (Reply) effect()        {}
func (Attach) effect()       {}
func (CopyMode) effect()     {}
func (ScrollPane) effect()   {}
