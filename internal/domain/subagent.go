package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// SubagentDotsSetting enables or disables ephemeral live subagent dots on parent
// agent panes and their active turns.
const SubagentDotsSetting = "ui.dot_subagents"

// SubagentDoneSecondsSetting is how long a finished or failed subagent stays in the list. 0: gone at once.
const (
	SubagentDoneSecondsSetting = "ui.subagent_done_seconds"
	DefaultSubagentDoneSeconds = 8
)

// SubagentState is what is known of a subagent. None of them is guessed.
type SubagentState string

// The states, in the order of the list.
const (
	SubagentNeedsInput SubagentState = "needs_input"
	SubagentFailed     SubagentState = "failed"
	SubagentRunning    SubagentState = "running"
	SubagentBackground SubagentState = "background" // it stopped and waits for work that it started
	SubagentUnknown    SubagentState = "unknown"    // open, but nothing says whether work goes on
	SubagentDone       SubagentState = "done"
)

var subagentOrder = []SubagentState{SubagentNeedsInput, SubagentFailed, SubagentRunning, SubagentBackground, SubagentUnknown, SubagentDone}

// Active reports whether the subagent still has work: it runs, waits for its own, or for a person.
func (s SubagentState) Active() bool {
	return s == SubagentNeedsInput || s == SubagentRunning || s == SubagentBackground
}

// Over reports whether the subagent ended, so that it stays only for a short time.
func (s SubagentState) Over() bool { return s == SubagentFailed || s == SubagentDone }

// Subagent describes a live, ephemeral subagent under a parent agent pane: a helper inside the
// agent, or a child pane. It disappears when its parent pane exits, and a short time after it ends.
type Subagent struct {
	ID             string    `json:"id"`
	PaneID         string    `json:"paneId"`
	Name           string    `json:"name"`
	Source         string    `json:"source,omitempty"`         // "hook", "transcript", or "pane"
	ChildPaneID    string    `json:"childPaneId,omitempty"`    // live child pane ID when source == "pane"
	TranscriptPath string    `json:"transcriptPath,omitempty"` // subagent transcript/log file if known
	StartedAt      time.Time `json:"startedAt,omitempty"`

	State      SubagentState `json:"state,omitempty"`      // an older daemon sends none: running
	Since      time.Time     `json:"since,omitempty"`      // since when it is in this state
	LastOutput time.Time     `json:"lastOutput,omitempty"` // zero if not known
	// Below counts the active subagents below this one, BelowNeedsInput those of them that
	// wait for a person.
	Below           int `json:"below,omitempty"`
	BelowNeedsInput int `json:"belowNeedsInput,omitempty"`
}

// CompareSubagents orders by parent pane, then state, then the oldest first.
func CompareSubagents(a, b Subagent) int {
	return cmp.Or(
		cmp.Compare(a.PaneID, b.PaneID),
		cmp.Compare(slices.Index(subagentOrder, a.State), slices.Index(subagentOrder, b.State)),
		a.Since.Compare(b.Since),
		a.StartedAt.Compare(b.StartedAt),
		cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		cmp.Compare(a.ID, b.ID),
	)
}
