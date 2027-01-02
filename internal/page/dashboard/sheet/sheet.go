// Package sheet is the picture of the Dashboard: where the gauges and cards stand, and how they are
// drawn. A View is plain data that the page changes; nothing in here changes it.
package sheet

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/o-tui/codeform"
)

// Mode is the minor mode in which the keys of this page are bound.
const Mode = "minor.page.dashboard"

// View is all that a picture of the page depends on, besides the screen.
type View struct {
	Board                *board.Board
	W, H                 int
	Gap                  int                // the free lines below each row
	Bars                 bool               // a bar beside the count of a task or a checklist
	BigDigits            bool               // 3-row half-block figures on scoreboard tiles
	ScoreboardSideBySide bool               // opt-out: side-by-side labels instead of centered below figures
	ShowActiveFlows      bool               // full-width active releases & pipelines strip below gauges
	ActiveFlowsMax       int                // maximum rows shown in the active flows strip (fallback 4)
	ShowUpdateBadge      bool               // opt-out: ui.dashboard_update_badge
	ShowComposer         bool               // opt-out: ui.dashboard_omni_composer
	ComposerLines        int                // ui.dashboard_omni_composer_lines (fallback 4)
	CodedFormsEnabled    bool               // opt-out: ui.dashboard_omni_coded_forms
	CodedSession         *codeform.Session  // active inline coded form below single-line composer
	Expandable           bool               // opt-out: ui.dashboard_expanded_card
	RowMenuBadge         bool               // opt-out: ui.row_menu_badge
	Update               page.PendingUpdate // cached pending update snapshot
	UpdateExpanded       bool               // inline expanded per-release details card under Update row
	Places               map[string]Place   // where the owner is in each list
	Section              string             // the list that has the focus
	VisibleSections      string             // ui.dashboard_visible_sections
	SectionOrder         string             // ui.dashboard_section_order
	OnGauges             bool               // the gauges have it instead
	Gauge                int
	OnUpdate             bool // the pinned Update button badge has focus
	OnActiveFlows        bool // the active releases & pipelines strip has focus
	ActiveFlowIdx        int
	OnComposer           bool   // the centered omni-composer has focus
	ComposerEditing      bool   // insert mode is active inside the centered omni-composer
	ComposerText         string // live text inside the centered omni-composer
	ComposerCursor       int    // rune cursor position inside ComposerText
	ComposerRoute        string // live deterministic route preview blueprint
	ComposerTone         string // semantic color tone for ComposerRoute
	Search               string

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
	DividerH   int          // lines at top of Span reserved for a Done (N) section divider
	Preview    []board.Line // what stands below its own lines
}

// Special Stop.Section values for top strips above the card grid.
const (
	StopGauge      = -1
	StopUpdate     = -2
	StopActiveFlow = -3
	StopComposer   = -4
)

// Stop is one place where the cursor can stand: a row, a list without rows, an update button,
// an active flow, or the gauges.
type Stop struct {
	Section, Row int // StopGauge, StopUpdate, StopActiveFlow, or >= 0 for section cards
	Top, Bottom  int
}
