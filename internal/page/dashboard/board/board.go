// Package board is what the Dashboard shows: for each list the rows of one page, the counts of its
// filters, and the gauges. A Board is never changed once it is made, so a frame draws it without
// asking for anything.
package board

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/codeform"
)

// The lists of the Dashboard.
const (
	Agents        = "agents"
	Questions     = "questions"
	Tasks         = "tasks"
	Panes         = "panes"
	Flows         = "flows"
	Links         = "links"
	Prompts       = "prompts"
	Helpers       = "helpers"
	Turns         = "turns"
	NewFromAgents = "new_from_agents"
	Topics        = "topics"
	Noise         = "noise"
)

// The filters. Every list has All first.
const (
	All       = "all"
	Unread    = "unread"
	Running   = "running"
	Working   = "working"
	NeedsYou  = "needs"
	Done      = "done"
	Answered  = "answered"
	Pinned    = "pinned"
	Starred   = "starred"
	Open      = "open"
	Idle      = "idle"
	Active    = "active"
	Blocked   = "blocked"
	PRs       = "prs"
	Docs      = "docs"
	Failed    = "failed"
	New       = "new"
	Requested = "requested"
	Auto      = "auto"
	Pages     = "pages"
)

// Query is what the page asks for. Show is a record to turn to, whatever page it is on. Open has
// the tasks that were unfolded or folded; "" stands for all of them.
type Query struct {
	Filters map[string]string
	Pages   map[string]int
	Sizes   Sizes
	Open    map[string]bool
	Noise   bool
	Show    domain.Ref
	// Checklists makes the tasks a list of checklists, or what is in the one with the ID Checklist.
	Checklists bool
	Checklist  string
	// AgentTasks lists the records of agent tasks. Without it the newest turn of each pane stands there.
	AgentTasks bool
	// Response is how many lines of its last answer a pane has.
	Response int
	// SectionOrder overrides ui.dashboard_section_order when non-empty.
	SectionOrder string
	// VisibleSections overrides ui.dashboard_visible_sections when non-empty.
	VisibleSections string
	Calls           []domain.AICall
	CallErr         string
}

// Sizes are how many rows a list has on one page. Tall caps two-line lists (Agents, Questions)
// when set, and Lined those of Panes, whose rows have the line of subagents. What is unfolded comes on top, up to Tree rows.
type Sizes struct{ List, Tall, Lined, Helpers, Tree int }

// Of is the size of one list.
func (s Sizes) Of(list string) int {
	switch list {
	case Helpers:
		return max(1, s.Helpers)
	case Panes:
		if s.Lined > 0 {
			return s.Lined
		}
	case Agents, Questions:
		if s.Tall > 0 {
			return s.Tall
		}
	}
	return max(1, s.List)
}

// Board is all that the page draws.
type Board struct {
	Gauges      []Gauge
	ActiveFlows []ActiveFlow
	TagPrograms []domain.TagProgram
	CodedForms  []codeform.Spec
	Sections    []Section
	DotNouns    []string
	DotStamp    int64
	Opened      []string // the tasks that had to unfold for Query.Show
	// Checklist is the one that is open, which can be another than the one that was asked for: the
	// one with Query.Show, or none when it is gone.
	Checklist string
}

// ActiveFlow is one actively running, paused, waiting, or queued release or pipeline rendered in
// the full-width live strip immediately below the Dashboard scoreboard.
type ActiveFlow struct {
	Record  domain.Record
	Kind    string // "release" or "pipeline"
	Title   string
	Branch  string
	Step    string
	Status  string // "running", "paused", "waiting", "queued"
	Done    int
	Total   int
	Elapsed time.Time
	Tone    string
}

// Gauge is one tile of the strip at the top. A click goes to Page or Section with Filter.
type Gauge struct {
	Figure, Label, Detail, Tone string
	Share                       int // percent for its bar, or -1 without one
	Section, Filter, Page       string
}

// Section is one list with the rows of the page that is shown. At is the row that was asked for
// with Query.Show, or -1.
type Section struct {
	ID, Title, Tone, NewKind string
	Filters                  []Filter
	Filter                   string
	Page, Pages              int
	Total, Unread            int
	At                       int
	Rows                     []Row
	Add, Empty               string // what it offers to add, and says without rows
	Back                     string // where it leads back to, when it is one level down
	Lists                    bool   // each row opens a list of its own
	ChecklistTree            bool   // render opened checklist with Checklists-page tree parity
	HasTreeIndent            bool   // reserve fold chevron column when nested items exist
	Preview                  int    // how many lines of its answer a row has at most
}

// Filter is one chip and how many rows it leaves.
type Filter struct {
	ID, Label string
	Count     int
}

// Row is one line of a list. Record is what actions apply to; a helper has none, but a Call.
type Row struct {
	SubagentRow           bool // the line of subagents stands below the title
	Record                domain.Record
	Call                  int64
	Pane                  string
	Title, Status, Tone   string
	Glyph, Detail         string
	StatusBadge           Pill   // primary status badge pill (e.g. on Panes rows)
	StatePill             Pill   // inline [state] suffix pill on checklist items
	GutterBar, GutterTone string // unfocused vertical gutter accent bar (▎/▏/┃)
	Pills                 []Pill
	Share                 int // percent, or -1
	Count                 string
	Since                 time.Time
	Unread, Starred       bool
	News                  []string // the unread turns that make it unread
	Pinned, Done          bool
	Fresh, Blank          bool // checklist parity: first/unstarted state, or blank spacer row
	Prompt                string
	Asked, Said           string // the last prompt on one line, and the lines of its answer
	Body                  []Line
	Dots                  []domain.DotSpec
	Style                 render.DotRenderOptions
	Branch                Branch
}

// Branch is where a row stands in a tree. Lead has the lines that connect it to the row above it.
type Branch struct {
	Lead        string
	Depth       int
	Folds, Open bool   // it has rows below it, and they show
	Hidden      int    // folded descendant count shown as (+N)
	Divider     string // completed-trees section heading drawn above this row (e.g. "Done (3)")
}

// Pill is a short label with the name of its colour.
type Pill struct{ Text, Tone string }

// Line is one paragraph of the inspector. Head is a heading.
type Line struct {
	Text, Tone string
	Head       bool
}
