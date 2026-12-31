package page

import "ofam.dev/mabuchii/internal/domain"

// Effect is a request to the shell, which carries them out in order.
type Effect interface{ effect() }

// Run executes a catalog action. The page then receives Finished.
type Run struct {
	Action string
	Args   map[string]any
}

// Confirm defers an effect until the user accepts the shared confirmation dialog.
type Confirm struct {
	Title, Target, Detail, Body string
	ConfirmLabel, CancelLabel   string
	Then                        Effect
}

func (Confirm) effect() {}

// Mode switches between insert and normal.
type Mode struct{ Insert bool }

// Status shows a message in the bottom bar.
type Status struct {
	Text  string
	IsErr bool
}

// Open takes a record to its noun’s home. An unset ref does nothing. Missing, if set, creates the record when it does not exist yet.
// NoHistory skips recording the current location in navigation history.
type Open struct {
	Ref       domain.Ref
	Missing   map[string]any
	NoHistory bool
}

// OpenDot goes to a linked record. NoHistory skips recording a navigation history entry.
type OpenDot struct {
	Ref       domain.Ref
	NoHistory bool
}

// DotMotion uses the same actions as the global dot bindings.
func DotMotion(delta int) Effect {
	switch delta {
	case -1:
		return Bound{Action: "dot.prev"}
	case 0:
		return Bound{Action: "dot.clear"}
	case 1:
		return Bound{Action: "dot.next"}
	}
	return StepDots{Delta: delta}
}

// StepDots carries a counted column motion. Repeating single steps would
// re-enter the strip after crossing its edge.
type StepDots struct{ Delta int }

// OpenModal opens a modal and shows it the record.
type OpenModal struct {
	Kind   string
	Record domain.Record
}

// GoTo switches to the page with this ID.
type GoTo struct{ Page string }

// FocusNav moves keyboard focus to the shell's main page navigation rail (Level 0).
type FocusNav struct{}

// Close closes the modal.
type Close struct{}

// Form opens a record for editing. Without a record it opens nothing.
type Form struct{ Record domain.Record }

// Pick opens a picker, then runs Action with the chosen ID as Arg. Create is the noun that
// typing a new title creates.
type Pick struct {
	Title, Hint        string
	Notice, NoticeTone string
	Choices            []Choice
	Create             string
	Action, Arg        string
	Args               map[string]any
	// Many lets people check several choices, starting with Selected; the chosen IDs arrive
	// joined by commas. Everything is the choice that stands for all of them, if there is one.
	Many       bool
	Selected   []string
	Everything string
}

// Choice is one row of a Pick. Color is the name of a semantic colour.
type Choice struct{ ID, Label, Detail, Badge, Color string }

// Prompt opens a text input dialog, then runs Action with the typed text as Arg,
// or sends Command{Name: Arg, Arg: text} back to the page when Action is empty.
type Prompt struct {
	Title, Body, Hint, Initial string
	Action, Arg                string
	Args                       map[string]any
}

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
// it switches directly to that page without pushing navigation history, and At is the record that gets
// the focus there. One that is gone leaves the focus where it was.
type Back struct {
	Else domain.Ref
	Page string
	At   domain.Ref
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

// Attach enters live terminal mode on a running pane. When OnAgents is true, it jumps to
// the pane on Agents and runs pane.attach.
type Attach struct {
	Pane     string
	OnAgents bool
}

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

// Patch updates properties on a record without a status message (unless Status is set on error).
// When Action is non-empty, the page receives Finished with that Action after the cache refreshes.
type Patch struct {
	Ref    domain.Ref
	Props  map[string]any
	Status bool
	Action string
}

// Delete removes a record silently.
type Delete struct{ Ref domain.Ref }

// InsertTask creates a blank task relative to AnchorID and answers with Created.
type InsertTask struct {
	ParentID, AnchorID, TodayDate string
	Level                         int
	Above                         bool
}

// Create creates a record of Kind with Props (optionally ordered relative to AnchorID
// among siblings sharing GroupProp/ParentID) and answers with Created.
type Create struct {
	Kind      string
	Props     map[string]any
	AnchorID  string
	Above     bool
	GroupProp string
	ParentID  string
}

// Bound runs a bound shell action (opening its form, picker or confirm dialog when needed).
type Bound struct {
	Action string
	Args   map[string]any
}

// ReplaySetup opens the Replay setup/load picker (file, target terminal/harness, submit template).
type ReplaySetup struct {
	File     string
	Target   string
	Template string
}

// ReplaySubmit formats Text with Template (default "%s\n") and sends it to Pane, recording a
// pre-submit output baseline so the full response is captured without loss.
type ReplaySubmit struct {
	Pane     string
	Text     string
	Template string
	StepIdx  int
}

// ReplayEditStep opens a prompt editor pre-filled with Prompt so the user can tweak a step.
type ReplayEditStep struct {
	StepIdx int
	Title   string
	Prompt  string
}

// ReplayCapture asks the shell to snapshot the full scrollback output of Pane for StepIdx.
type ReplayCapture struct {
	Pane    string
	StepIdx int
}

// QuickTerminal spawns a new shell terminal in TaskID (or active workspace) and attaches immediately.
type QuickTerminal struct {
	TaskID string
}

// Result is the answer of a dialog, for the code that opened it.
type Result struct{ Value any }

func (Result) effect()         {}
func (Run) effect()            {}
func (Mode) effect()           {}
func (Status) effect()         {}
func (Open) effect()           {}
func (GoTo) effect()           {}
func (FocusNav) effect()       {}
func (Close) effect()          {}
func (Form) effect()           {}
func (Pick) effect()           {}
func (Prompt) effect()         {}
func (Ask) effect()            {}
func (Undo) effect()           {}
func (Reapply) effect()        {}
func (Back) effect()           {}
func (ShowChange) effect()     {}
func (UseProfile) effect()     {}
func (OpenDot) effect()        {}
func (StepDots) effect()       {}
func (OpenModal) effect()      {}
func (SaveDraft) effect()      {}
func (SubmitPrompt) effect()   {}
func (PickTask) effect()       {}
func (Reply) effect()          {}
func (Attach) effect()         {}
func (CopyMode) effect()       {}
func (ScrollPane) effect()     {}
func (Patch) effect()          {}
func (Delete) effect()         {}
func (InsertTask) effect()     {}
func (Create) effect()         {}
func (Bound) effect()          {}
func (ReplaySetup) effect()    {}
func (ReplaySubmit) effect()   {}
func (ReplayEditStep) effect() {}
func (ReplayCapture) effect()  {}
func (QuickTerminal) effect()  {}
