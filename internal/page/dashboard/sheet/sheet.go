// Package sheet is the picture of the Dashboard: where the gauges and cards stand, and how they are
// drawn. A View is plain data that the page changes; nothing in here changes it.
package sheet

import "ofam.dev/mabuchii/internal/page/dashboard/board"

// Mode is the minor mode in which the keys of this page are bound.
const Mode = "minor.page.dashboard"

// View is all that a picture of the page depends on, besides the screen.
type View struct {
	Board    *board.Board
	W, H     int
	Gap      int              // the free lines below each row
	Bars     bool             // a bar beside the count of a task or a checklist
	Places   map[string]Place // where the owner is in each list
	Section  string           // the list that has the focus
	OnGauges bool             // the gauges have it instead
	Gauge    int
	Search   string

	Cards          []Card
	Height, Scroll int // of the sheet with all cards, and its first line that shows

	Hidden, Peek bool // the inspector is turned off, or opened over a small page
	Inspect      int  // the first line of it that shows

	DraftIn, Draft string // the text that is being typed, and in which list
	Caret          int
}

// Place is where the owner is in one list.
type Place struct {
	Filter    string
	Page, Row int
}

// Card is where a list stands on the long sheet that scrolls below the header.
type Card struct {
	Section, Col int
	X, Y, W, H   int
	Rows         []Span // of each row, or of the line that says that there is none
}

// Span is where a row stands in its card. H are its lines and Step also the free ones below it.
type Span struct {
	Y, H, Step int
	Preview    []board.Line // what stands below its own lines
}

// Stop is one place where the cursor can stand: a row, a list without rows, or the gauges.
type Stop struct {
	Section, Row int // the section is -1 for the gauges
	Top, Bottom  int
}
