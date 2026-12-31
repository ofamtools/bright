// Package board is what the Dashboard shows: for each list the rows of one page, the counts of its
// filters, and the gauges. A Board is never changed once it is made, so a frame draws it without
// asking for anything.
package board

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// The lists of the Dashboard.
const (
	Agents    = "agents"
	Questions = "questions"
	Tasks     = "tasks"
	Panes     = "panes"
	Flows     = "flows"
	Links     = "links"
	Helpers   = "helpers"
	Noise     = "noise"
)

// The filters. Every list has All first.
const (
	All      = "all"
	Unread   = "unread"
	Running  = "running"
	NeedsYou = "needs"
	Done     = "done"
	Answered = "answered"
	Pinned   = "pinned"
	Open     = "open"
	Idle     = "idle"
	Active   = "active"
	Blocked  = "blocked"
	PRs      = "prs"
	Docs     = "docs"
	Failed   = "failed"
	New      = "new"
)

// Query is what the page asks for. Show is a record to turn to, whatever page it is on.
type Query struct {
	Filters map[string]string
	Pages   map[string]int
	Size    int
	Noise   bool
	Show    domain.Ref
	Calls   []domain.AICall
	CallErr string
}

// Board is all that the page draws.
type Board struct {
	Gauges   []Gauge
	Sections []Section
	DotNouns []string
	DotStamp int64
}

// Gauge is one tile of the strip at the top. A click goes to Section with Filter.
type Gauge struct {
	Figure, Label, Detail, Tone string
	Share                       int // percent for its bar, or -1 without one
	Section, Filter             string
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
}

// Filter is one chip and how many rows it leaves.
type Filter struct {
	ID, Label string
	Count     int
}

// Row is one line of a list. Record is what actions apply to; a helper has none, but a Call.
type Row struct {
	Record              domain.Record
	Call                int64
	Pane                string
	Title, Status, Tone string
	Glyph, Detail       string
	Pills               []Pill
	Share               int // percent, or -1
	Count               string
	Since               time.Time
	Unread, Starred     bool
	News                []string // the unread turns that make it unread
	Pinned, Done        bool
	Prompt              string
	Body                []Line
	Dots                []domain.DotSpec
	Style               render.DotRenderOptions
}

// Pill is a short label with the name of its colour.
type Pill struct{ Text, Tone string }

// Line is one paragraph of the inspector. Head is a heading.
type Line struct {
	Text, Tone string
	Head       bool
}
