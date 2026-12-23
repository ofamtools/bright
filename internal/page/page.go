// Package page is the contract between the app shell and a page that lives in its own
// package. A page keeps its state private: it reads a Snapshot, changes only in Do, and
// asks for everything else by returning Effects.
package page

import (
	"iter"
	"time"

	"bright/internal/domain"
	"bright/internal/render"
)

type Page interface {
	// Facts describes the page now. It changes nothing.
	Facts(s Snapshot) Facts
	// Do is the only method that changes the page's state.
	Do(in Intent, s Snapshot) []Effect
	// Draw paints inside c.Area. It changes nothing.
	Draw(c Canvas, s Snapshot)
}

// Spec registers a page with the shell.
type Spec struct {
	New  func() Page
	Keys []Key
	// KeysFirst lets the page's keys win over the shell's counts, chords and esc.
	KeysFirst bool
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
	// Starred also finds the star of a live pane, which its record does not carry.
	Starred(rec domain.Record) bool
	Now() time.Time
	TaskTitle(id string) string
	PaneTitle(id string) string
	// ProjectTitle is the project that a record belongs to, by itself or through its task or
	// pane.
	ProjectTitle(rec domain.Record) string
	// Dots are the records linked to rec, and how to draw them.
	Dots(rec domain.Record) ([]domain.DotSpec, render.DotRenderOptions)
	// FocusedDot is the linked record that has the focus, if one has.
	FocusedDot() (domain.DotSpec, bool)
	// Pages are the number keys and names of the main pages.
	Pages() iter.Seq2[string, string]
	// Search is the text of the search box that pages without their own share.
	Search() string
	Flag(setting string, fallback bool) bool
	// StepRecords are the stored steps of a pipeline, in order. Steps is what it runs: those
	// that are not archived, or else the steps written in the pipeline itself.
	StepRecords(pipe domain.Record) []domain.Record
	Steps(pipe domain.Record) []Step
	// Run describes a pipeline run.
	Run(run domain.Record) RunInfo
}

// Step is one step of a pipeline. Detail is its prompt, command or other instruction.
type Step struct {
	Name, Kind, Harness, Detail string
	Starred                     bool
}

// RunInfo is the task a run is for, the run in one line, and the result of each step so far.
type RunInfo struct {
	Task, Header string
	Results      []StepResult
}

type StepResult struct {
	Status, Output string
	DurationMs     int64
}

// Facts is what the shell needs to know to route keys and run motions.
type Facts struct {
	Focused    domain.Record // the record that actions apply to
	HasFocused bool
	Cursor     Cursor
	// Editing means that typed characters go to the page. Caret and TextLen describe
	// its text.
	Editing        bool
	Caret, TextLen int
	// Badge names the page in the top bar, if it has no tab there.
	Badge Badge
	// Search is the page's own search box, or nil if it uses the shared one.
	Search *SearchBox
	// NewKind is the noun that "new record" makes here, if the page chooses it.
	NewKind string
	// Extra holds the page's own guard names for Key.When.
	Extra map[string]string
}

// Badge is a label with the name of its semantic colour.
type Badge struct{ Text, Color string }

// SearchBox is the text of a page's own search box. The shell draws it, and sends each
// edit back as a Search intent.
type SearchBox struct {
	Text  string
	Caret int
}

// Cursor describes the list that motions move through. Chrome is the number of lines
// around the list, and RowHeight the lines per row, so the shell can size a page motion.
type Cursor struct {
	At, Size, Chrome, RowHeight int
	InHistory                   bool // going back or forward to the page restores At
}

// Canvas is one frame's drawing surface.
type Canvas struct {
	Screen  *render.Screen
	Area    render.Rect
	Palette render.Palette
	Live    bool // false while a task modal covers the page
}

// Key is a page-local key: in Mode, and while When holds, Name sends Intent. When uses
// the same guard language as the bindings, over Facts.Extra. The shell adds "counting"
// (a count such as 12j is being typed) and "pasting". EndsCount drops that count.
type Key struct {
	Name, Mode, When string
	EndsCount        bool
	Intent           Intent
}
