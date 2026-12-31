// Package page is the contract between the app shell and a page that lives in its own
// package. A page keeps its state private: it reads a Snapshot, changes only in Do, and
// asks for everything else by returning Effects.
package page

import (
	"cmp"
	"iter"
	"maps"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type Page interface {
	// Facts describes the page now. It changes nothing.
	Facts(s Snapshot) Facts
	// Do is the only method that changes the page's state.
	Do(in Intent, s Snapshot) []Effect
	// Draw paints inside c.Area. It changes nothing.
	Draw(c Canvas, s Snapshot)
}

// Waker is a page whose picture changes with time alone. The shell redraws it at WakeAt;
// a zero time asks for nothing.
type Waker interface {
	WakeAt() time.Time
}

// Finder is a page that knows which rows of its cursor match a search, in order. False means that
// it cannot say so for what has the focus now; the shell then goes through the rows one by one.
type Finder interface {
	Found(s Snapshot, match domain.FilterMatcher) (rows []int, known bool)
}

// Action is one registered catalog action, as plain data for pages that inspect actions.
type Action struct {
	ID, Noun, Verb, Title, Description string
	Tier, Mode, DefaultKey, ShortLabel string
	When                               string
	TargetKinds                        []string
	Single, Sends                      bool // one record at a time; asks before it goes to several
}

// ActionCatalog is an optional Snapshot capability exposing all registered catalog actions.
type ActionCatalog interface {
	Actions() []Action
}

// PageTarget describes one page of Mabuchii for pickers and noun-to-page listings.
type PageTarget struct {
	ID, Label, Icon, Color string
	Custom                 bool
	Kinds                  []string
}

// Dirty is what is dirty in the worktrees of a record. Stamp changes with every read.
type Dirty struct {
	Trees []domain.DirtyTree
	Stamp int64
}

// Count is how many files that are.
func (u Dirty) Count() int {
	n := 0
	for _, t := range u.Trees {
		n += t.List.Count
	}
	return n
}

// PaneFamily is an optional Snapshot capability: the non-archived side-panes whose parent is paneID,
// shells and live first.
type PaneFamily interface {
	ChildPanes(paneID string) []domain.Record
}

// PaneTurns is an optional Snapshot capability: when the newest non-archived turn of a pane began.
type PaneTurns interface{ PaneLatestTurn(paneID string) time.Time }

func PaneLatestTurn(s Snapshot, paneID string) time.Time {
	if t, ok := s.(PaneTurns); ok {
		return t.PaneLatestTurn(paneID)
	}
	return time.Time{}
}

// PaneUnreadTurns is an optional Snapshot capability: cached unread finished non-shell turns per pane.
type PaneUnreadTurns interface{ PaneUnreadTurns(paneID string) int }

func PaneUnreadCount(s Snapshot, paneID string) (int, bool) {
	if u, ok := s.(PaneUnreadTurns); ok {
		return u.PaneUnreadTurns(paneID), true
	}
	return 0, false
}

// RecordCounter is an optional Snapshot capability returning the stored record count of a noun
// without triggering a lazy cache load.
type RecordCounter interface{ RecordCount(kind string) int }

// UndoTreeSource is an optional Snapshot capability exposing the persistent branching undo/redo tree.
type UndoTreeSource interface {
	UndoTree() domain.UndoTreeSnapshot
}

// UndoTreeOf returns the branching undo/redo tree from s when available.
func UndoTreeOf(s Snapshot) domain.UndoTreeSnapshot {
	if src, ok := s.(UndoTreeSource); ok {
		return src.UndoTree()
	}
	return domain.UndoTreeSnapshot{}
}

// StoredSteps is an optional Snapshot capability: the steps of a pipeline that are records, with archived ones.
type StoredSteps interface {
	StepRecords(pipe domain.Record) []domain.Record
}

// ProjectTitle is the project that a record belongs to, by itself or through its task or pane.
func ProjectTitle(s Snapshot, rec domain.Record) string {
	if mark := s.ProjectMark(rec); mark.Assigned {
		return mark.Title
	}
	return cmp.Or(strings.TrimSpace(rec.StringProp("projectId")), "Unassigned Project")
}

// DirtyFiles is an optional Snapshot capability: what git said last about the worktrees of a
// record. It never asks git itself.
type DirtyFiles interface {
	Dirty(ref domain.Ref) Dirty
}

// PageDirectory is an optional Snapshot capability exposing all built-in and custom pages.
type PageDirectory interface {
	PageTargets() []PageTarget
}

// RunningWindow is an optional Snapshot capability: the release that this window runs, or ""
// for a development build, the key that an action has now, or "", and whether a repo is the one that
// it was built from.
type RunningWindow interface {
	RunningVersion() string
	KeyFor(action string) string
	OwnRepo(repo domain.Record) bool
}

// ReleaseChanges is an optional Snapshot capability: the change records, and those of releases
// that are installed or built into this binary but have no records yet.
type ReleaseChanges interface {
	Changes(search string) []domain.Record
}

// DaemonVersion is an optional Snapshot capability: the release that the background daemon runs
// (or last wrote the database), or "" when unknown.
type DaemonVersion interface {
	DaemonVersion() string
}

// PageWords is an optional Snapshot capability: a note of a release with the keys that open its
// pages now.
type PageWords interface {
	WithPageKeys(version, text string) string
	StepsWithPageKeys(version string, steps []domain.ChangeStep) []domain.ChangeStep
}

// ReleaseHistory is an optional Snapshot capability: what each release added, changed and
// removed, what a setting or binding is before anybody changes it, and what there is of one
// sort (such as noun, page or theme) to fill a value with.
type ReleaseHistory interface {
	Release(version string) (domain.Release, bool)
	Default(ref domain.Ref) (domain.Builtin, bool)
	Members(word string) []Choice
}

// Spec registers a page with the shell.
type Spec struct {
	New  func() Page
	Keys []Key
	// KeysFirst lets the page's keys win over the shell's counts, chords and esc.
	KeysFirst bool
	// Cycles is what sends the page on and back through its tabs or views. See package cycles.
	Cycles func(of string, holds func(when string) bool) (next, back Intent)
}

// Snapshot is the shared data a page may read. Records are shared: do not write to Props.
type Snapshot interface {
	// Records is the loaded list of one noun, in its page order. Asking for a noun the shell
	// does not load is a programming error.
	Records(kind string) iter.Seq[domain.Record]
	// Record is one record of any noun, even an archived one.
	Record(ref domain.Ref) (domain.Record, bool)
	// Latest is up to limit records of any noun, the last changed first, without the archived.
	Latest(kind string, limit int) []domain.Record
	// Find lists the records of any noun, narrowed by search but by no other filter.
	Find(kind, search string) []domain.Record
	// Schemas describes every noun, and Count is how many records one has.
	Schemas() []domain.NounSchema
	Count(kind string) int
	// Text is a property as people read it: a reference shows the title of its record.
	Text(rec domain.Record, prop string) string
	// Current is one record as it is now: a live pane is merged with its stored record.
	Current(ref domain.Ref) (domain.Record, bool)
	// Style is a noun's icon and the name of its semantic colour.
	Style(kind string) (icon, color string)
	// LivePanes are the running terminals. Records("pane") are the stored ones.
	LivePanes() iter.Seq[domain.Record]
	// Workspace is the running terminals of a task, or all of them without one.
	Workspace(taskID string) []Pane
	// Artifacts is what a pane or its task has produced, such as questions and links.
	Artifacts(paneID, taskID string) []domain.Record
	// Starred also finds the star of a live pane, which its record does not carry.
	Starred(rec domain.Record) bool
	Now() time.Time
	TaskTitle(id string) string
	PaneTitle(id string) string
	// ProjectMark is the resolved project badge and color for rec, including inheritance.
	// When no project applies, Assigned is false, Title is "NO PROJECT", and Color is the
	// warning color.
	ProjectMark(rec domain.Record) ProjectMark
	// Dots are the records linked to rec, and how to draw them.
	Dots(rec domain.Record) ([]domain.DotSpec, render.DotRenderOptions)
	// FocusedDot is the linked record that has the focus, if one has.
	FocusedDot() (domain.DotSpec, bool)
	// Pages are the number keys and names of the main pages.
	Pages() iter.Seq2[string, string]
	// Search is the text of the search box that pages without their own share.
	Search() string
	Flag(setting string, fallback bool) bool
	// Steps is what a pipeline runs: its stored steps that are not archived, or else the steps
	// written in the pipeline itself.
	Steps(pipe domain.Record) []Step
	// Run describes a pipeline run.
	Run(run domain.Record) RunInfo
	// FilterMode is how the app filters records of a kind now, "*" for any kind. The app owns
	// the mode: every search box, list and dialog filters by this one.
	FilterMode(kind string) domain.FilterModeSpec
	// RecentLines is the last n non-empty terminal lines of a live pane.
	RecentLines(paneID string, n int) []string
	// PaneAlive reports whether paneID is running (or not exited in stored state without a mux).
	PaneAlive(paneID string) bool
	// LinkedTasks are the task IDs linked to ref by a relation edge.
	LinkedTasks(ref domain.Ref) []string
	// Relations are the links of one kind between any records, or all of them for "".
	Relations(edge string) []domain.Relation
	// TrackedTasks are the task IDs linked to ref by a "tracks" relation edge.
	TrackedTasks(ref domain.Ref) []string
	// Replying is the thread that the reply box is open under, if any.
	Replying() (domain.Ref, bool)
	// Version changes whenever Records, TaskTree, TrackedTasks or LinkedTasks may answer
	// differently. Live panes change without it.
	Version() int64
	// Epoch is the change counter of the loaded snapshot, which advances whenever the cache
	// reloads after a write. It is never newer than the data returned by this Snapshot.
	Epoch() int64
	// Graph is the relations (up to depth hops) and change history around ref.
	Graph(ref domain.Ref, depth int) Graph
	// Label is a record's short human name, or its ID when not found.
	Label(ref domain.Ref) string
	// Projects are the projects that ref belongs to.
	Projects(ref domain.Ref) []domain.Record
	// MainSize is the available main width, screen height, and full screen width.
	MainSize() (w, h, fullW int)
	// TaskTree is all tasks in tree order, without search or tag filters.
	TaskTree() []domain.Record
}

// Graph is one record's relations (direct and via neighbors) and its change history.
type Graph struct {
	Root     domain.Record
	Direct   []Neighbor
	Indirect []Neighbor
	History  []domain.ChangeSet
}

// Neighbor is one record connected to a Graph's Root.
type Neighbor struct {
	Record    domain.Record
	Direction string
	Edge      string
	ViaRef    domain.Ref
	ViaLabel  string
}

// Step is one step of a pipeline. Detail is its prompt, command or other instruction.
type Step struct {
	ID, Name, Kind, Harness, Detail string
	Prompt, Command, Expect, Action string
	Args                            map[string]any
	Starred                         bool
}

// RunInfo is the task a run is for, the run in one line, and the result of each step so far.
type RunInfo struct {
	Task, Header string
	Results      []StepResult
	Ticking      bool // a step is running, so its duration changes with time
}

// StepAttempt records one execution of a step as pages show it.
type StepAttempt struct {
	Attempt   int
	StartedAt time.Time
	EndedAt   time.Time
	Status    string
	WaitMs    int64
	WorkMs    int64
	Error     string
	Summary   string
}

// Took is how long this attempt ran.
func (a StepAttempt) Took() time.Duration {
	if a.StartedAt.IsZero() || a.EndedAt.IsZero() {
		return time.Duration(a.WaitMs+a.WorkMs) * time.Millisecond
	}
	return max(0, a.EndedAt.Sub(a.StartedAt))
}

// StepResult is one step of a run as the run has it. Pane is the terminal of its agent, and
// Output the first part of what it printed.
type StepResult struct {
	ID, Name, Kind, Pane string
	Status, Output       string
	DurationMs           int64
	Started              time.Time // zero in runs from before it was stored
	Attempts             int
	History              []StepAttempt
}

// RunFollower is an optional Snapshot capability: the runs that the engine is busy with, or
// false when it can't be asked.
type RunFollower interface {
	FollowedRuns() ([]string, bool)
}

// StepOutputs is an optional Snapshot capability: everything that step number i of a run
// printed, from the file that the run keeps, or "" when there is none.
type StepOutputs interface {
	StepOutput(run domain.Record, i int) string
}

// CheckIns is an optional Snapshot capability: what Mabuchii asked the agents of a run, and what they said.
type CheckIns interface {
	CheckIns(runID string) []domain.Record
}

// Facts is what the shell needs to know to route keys and run motions.
type Facts struct {
	Focused    domain.Record // the record that actions apply to
	HasFocused bool
	Cursor     Cursor
	// Pane is the row of the selected terminal in the Workspace, on a page that shows one.
	// The shell attaches, scrolls and copies that terminal.
	Pane int
	// Editing means that typed characters go to the page. Caret, TextLen, and EditText
	// describe its active text buffer.
	Editing        bool
	Caret, TextLen int
	EditText       string
	// TakesKeys means that each key in normal mode goes to the page first, as a Press.
	TakesKeys bool
	// CaretMotions means that column motions move the caret when the page is not Editing.
	CaretMotions bool
	// TerminalUnfocused means that even when a pane is selected or drawn on screen, the page's
	// current focus is not on the live terminal surface (so Enter runs page actions, not pane.attach).
	TerminalUnfocused bool
	// Places are the full paths on the disk that Show in Finder offers here, the first one
	// first. Without any it is the place of the Focused record.
	Places []string
	// Guards are what the when of a binding can read about this page, such as tasksList==roots.
	Guards map[string]string
	// Badge names the page in the top bar, if it has no tab there.
	Badge Badge
	// Search is the page's own search box, or nil if it uses the shared one.
	Search *SearchBox
	// ModeFor is the kind of record that the search here filters by Snapshot.FilterMode, "*"
	// for any. It is empty where the search has a way of its own, and then no mode is offered.
	ModeFor string
	// MarksMatches means that the page marks what the search found by itself. The shell marks
	// it on every other page that has a ModeFor.
	MarksMatches bool
	// NewKind is the noun that "new record" makes here, if the page chooses it.
	NewKind string
	// Insets means that the page draws Canvas.Inset below the row of its focused record.
	Insets bool
	// View is the ID of the view that draws what has the focus, or the whole page, if one does.
	View string
	// DetailView is the ID of the view that draws the focused row once more, in a detail beside it.
	DetailView string
	// About tells the Inspector of what has the focus when that is no record.
	About *About
	// Extra holds the page's own guard names for Key.When. A page whose h and l step along
	// something that no other fact shows tells the place with SetAcross.
	Extra map[string]string
	// MinorModes are additional Emacs-style minor modes exposed by this page (e.g. minor.tool.<id>).
	MinorModes []string
}

// SetAcross tells the shell where h and l stand in the focused row. While it changes, the
// motion stayed in the page and does not cross into the next region.
func (f *Facts) SetAcross(at int) {
	if f.Extra == nil {
		f.Extra = map[string]string{}
	}
	f.Extra["across"] = strconv.Itoa(at)
}

// MovedFrom is whether the page put its focus somewhere else since before.
func (f Facts) MovedFrom(before Facts) bool {
	return before.Cursor != f.Cursor || before.Pane != f.Pane || before.Focused.Ref() != f.Focused.Ref() ||
		before.Editing != f.Editing || before.Caret != f.Caret || !maps.Equal(before.Extra, f.Extra)
}

// About is a thing that is no record, as the Inspector shows it: a line below its title, facts,
// and the keys that work on it.
type About struct {
	Title, Line string
	Color       string // the semantic colour of Line
	Facts, Keys [][2]string
}

// Badge is a label with the name of its semantic colour.
type Badge struct{ Text, Color string }

// ProjectMark is the resolved project title and color for a record.
type ProjectMark struct {
	Title     string
	Color     vt.Color
	Inherited bool
	Assigned  bool
}

// SearchBox is the text of a page's own search box. The shell draws it, and sends each
// edit back as a Search intent.
type SearchBox struct {
	Text  string
	Caret int
}

// ScrollsPastEnd says whether lists scroll on past their last row, up to the scrolloff margin.
func ScrollsPastEnd(s Snapshot) bool {
	return s != nil && s.Flag(domain.ScrollPastEndSetting, true)
}

// Cursor describes the list that motions move through. Chrome is the number of lines
// around the list, and RowHeight the lines per row, so the shell can size a page motion.
// Columns is how many rows are side by side, if more than one. ViewTop and ViewBottom
// report the inclusive first and last row indices visible in the current viewport when
// HasViewport is true.
type Cursor struct {
	At, Size, Chrome, RowHeight, Columns int
	ViewTop, ViewBottom                  int
	HasViewport                          bool
	InHistory                            bool // going back or forward to the page restores At
}

// Canvas is one frame's drawing surface.
type Canvas struct {
	Screen  *render.Screen
	Area    render.Rect
	Palette render.Palette
	Live    bool // false while the keys are not in the page: in a modal over it, or in the list of pages
	Covered bool // a modal lies over the page, as Settle says it too
	Tabbed  bool // a tab line above the page names it already
	// Terminal puts a live pane on the screen. The shell draws it, sizes it and sends it the
	// keys.
	Terminal func(Terminal)
	// Inset is what to leave room for below one record's row.
	Inset Inset
}

// Terminal is a request for a pane's screen in Area. Header is an optional 1-row strip
// where the shell paints live/detached/copy-mode status. Focused marks the one that keys
// go to once it is attached. Window is the part of Area that shows the terminal, empty for all
// of it: the last rows that have text, and the cursor. The terminal keeps the size of Area.
type Terminal struct {
	Pane    string
	Area    render.Rect
	Window  render.Rect
	Header  render.Rect
	Focused bool
}

// Pane is one running terminal. Task may come from a link, which Record does not show.
// Scrolled is how many lines it is scrolled back, out of History.
type Pane struct {
	Record            domain.Record
	Task              string
	Scrolled, History int
	Waiting           Waiting
	Edge              render.Edge // of its border, while its agent has a new decision
	Attached          bool        // the keys go to it
}

// Waiting is the messages that wait for a pane, and how to mark it. Bg is the background of
// the pane while it is Themed.
type Waiting struct {
	Count    int
	Newest   domain.Record
	Themed   bool
	Mark, Bg vt.Color
}

// Key is a page-local key: in Mode, and while When holds, Name sends Intent. When uses
// the same guard language as the bindings, over Facts.Extra. The shell adds "counting"
// (a count such as 12j is being typed) and "pasting". EndsCount drops that count.
type Key struct {
	Name, Mode, When string
	EndsCount        bool
	Intent           Intent
}

// Update delivers a typed page-specific command value from the shell to an open page or dialog.
type Update struct{ Value any }

func (Update) intent() {}
