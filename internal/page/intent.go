package page

import "ofam.dev/mabuchii/internal/domain"

// Intent is something that happened which the page may react to.
type Intent interface{ intent() }

// Command is a page's own named operation, sent by its Keys. N and Arg are its optional
// numeric and string arguments.
type Command struct {
	Name string
	N    int
	Arg  string
}

// Select moves the cursor of the focused list to row Index.
type Select struct{ Index int }

// JumpRoot jumps across root-level items in a tree (or sections in a sectioned list)
// by Delta steps (negative = previous root, positive = next root).
type JumpRoot struct{ Delta int }

// Column is a horizontal motion, and Window switches focus to a neighboring pane
// (horizontal by default, or vertical when Vertical is true via ctrl+w j/k).
type (
	Column struct{ Step int }
	Window struct {
		Step     int
		Vertical bool
	}
)

// Show moves the cursor to a record, if the page lists it. A modal gets it when it opens, without a record if it
// has none to start on.
type Show struct{ Record domain.Record }

// Reveal moves the cursor to a record like Show, and also brings it into sight when a filter,
// a view, a fold or a done section of the page hides it. The page keeps what the user saved.
type Reveal struct{ Record domain.Record }

// ShowChange opens a change set.
type ShowChange struct{ Change domain.ChangeSet }

// OpenRecord opens a record on the Show page. From is the page it came from, or "" when
// already on Show; Restore keeps the current cursor and stack for navigation history.
type OpenRecord struct {
	Ref     domain.Ref
	From    string
	Restore bool
}

// Undone reports the result of an Undo effect. Record is the record after it.
type Undone struct {
	Undo   Undo
	Record domain.Record
	Err    error
}

// Type is one typed character, Edit a readline operation, and ReplaceText an atomic
// replacement of Back runes immediately before the caret with Text.
type (
	Type        struct{ Rune rune }
	Edit        struct{ Op string }
	ReplaceText struct {
		Back int
		Text string
	}
)

// Caret is a Vim motion or edit in the page's text, repeated Count times.
type Caret struct {
	Key   string
	Count int
}

// Search edits the page's own search box with a typed character, one pasted text or a
// readline operation. The operation "clear" empties it.
type Search struct {
	Rune  rune
	Paste string
	Op    string
}

// Settle comes before each Draw. The size or the data may have changed, so the page
// brings its cursors and scroll positions back into range. Covered is true while a modal
// sits over the page.
type Settle struct {
	W, H      int
	Covered   bool
	Scrolloff int
}

// Finished reports the result of a Run effect. Text is the text that was sent, when the owner
// could still change it after the page asked.
type Finished struct {
	Action string
	Text   string
	Err    error
}

// Created reports a record created by an InsertTask effect.
type Created struct{ Record domain.Record }

// PaneReplied reports that the owner just submitted a reply or prompt to PaneID
// (creating TurnID when known). Pages that track per-pane turn offsets or
// conversation cursors advance that pane's card or view to its newest turn.
type PaneReplied struct {
	PaneID string
	TurnID string
}

// ReplayConfigured delivers the chosen replay setup (optional file, target pane/harness, submit template).
type ReplayConfigured struct {
	File     string
	Target   string
	Harness  string
	PaneID   string
	Template string
}

// ReplayStepEdited delivers the tweaked prompt text for StepIdx from the step editor modal.
type ReplayStepEdited struct {
	StepIdx int
	Prompt  string
}

// ReplayPaneEvent reports a live replay pane's status and full captured output delta since submit.
type ReplayPaneEvent struct {
	Pane           string
	Status         string // running, idle, needs_input, exited
	AskingQuestion bool
	Output         string
	StepIdx        int
	ManualCapture  bool
}

// Click reports a left-click on a hit zone painted by this page during the last frame.
type Click struct {
	Kind   string
	ID     string
	Index  int
	Sub    int
	X, Y   int
	Double bool
}

// Wheel reports a mouse wheel scroll over a hit zone painted by this page.
// Negative Delta scrolls up; positive Delta scrolls down.
type Wheel struct {
	Delta int
	Kind  string
	ID    string
	X, Y  int
}

func (Command) intent()          {}
func (Select) intent()           {}
func (JumpRoot) intent()         {}
func (Column) intent()           {}
func (Window) intent()           {}
func (Click) intent()            {}
func (Wheel) intent()            {}
func (Show) intent()             {}
func (Reveal) intent()           {}
func (ShowChange) intent()       {}
func (OpenRecord) intent()       {}
func (Undone) intent()           {}
func (Type) intent()             {}
func (Edit) intent()             {}
func (ReplaceText) intent()      {}
func (Caret) intent()            {}
func (Settle) intent()           {}
func (Finished) intent()         {}
func (Created) intent()          {}
func (PaneReplied) intent()      {}
func (Search) intent()           {}
func (ReplayConfigured) intent() {}
func (ReplayStepEdited) intent() {}
func (ReplayPaneEvent) intent()  {}
