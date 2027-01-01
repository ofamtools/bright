package page

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/pill"
)

// SubagentLine is the line below the name of a pane: one mark for each of its subagents.
type SubagentLine struct {
	Marks pill.MarkLine
	// Below counts the subagents below the listed ones. NeedsYou is set when one of them
	// waits for a person.
	Below    int
	NeedsYou bool
	// Readout says what the focused mark stands for, or is empty.
	Readout string
}

// SubagentLines is an optional Snapshot capability: the line of the subagents of a pane. rec is
// the pane, or a turn of it (only the newest or the open one has the line). It is false when rec
// has no line, so that a row keeps its height.
type SubagentLines interface {
	SubagentLine(rec domain.Record, pal render.Palette) (SubagentLine, bool)
	// HasSubagentLine is SubagentLine's answer without the marks, for the height of a row.
	HasSubagentLine(rec domain.Record) bool
	// SubagentStamp changes when a row can have become taller or shorter. A page that keeps
	// row heights puts it into its key.
	SubagentStamp() uint64
}

// SubagentRoster is an optional Snapshot capability exposing active subagents and their
// generation counter without adding methods to Snapshot.
type SubagentRoster interface {
	ActiveSubagents() []domain.Subagent
	SubagentVersion() uint64
}

// Subagent hit zones: a mark opens its subagent, and the count the page of the pane. The
// shell answers both, so that no page has to.
const (
	SubagentHit     = "subagent"
	SubagentMoreHit = "subagent_more"
)

// PaneRef stands for a pane by its ID, where a row of another noun only mentions it.
func PaneRef(id string) domain.Record { return domain.Record{Kind: "pane", ID: id} }

// PaneOf is the pane whose line of subagents a row about rec has: rec itself when it is a pane
// or a turn, else the pane that it names, if any.
func PaneOf(rec domain.Record) domain.Record {
	if rec.Kind == "pane" || rec.Kind == "turn" {
		return rec
	}
	if id := rec.StringProp("paneId"); id != "" {
		return PaneRef(id)
	}
	return domain.Record{}
}

// PickerPane is the Pane of a picker row that stands for rec: its ID when rec is a pane.
func PickerPane(rec domain.Record) string {
	if rec.Kind == "pane" {
		return rec.ID
	}
	return ""
}
