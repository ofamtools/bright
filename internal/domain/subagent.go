package domain

import "time"

// SubagentDotsSetting enables or disables ephemeral live subagent dots on parent
// agent panes and their active turns.
const SubagentDotsSetting = "ui.dot_subagents"

// Subagent describes a live, ephemeral subagent currently running under a parent
// agent pane. It exists only while active and disappears automatically when it
// completes or its parent pane exits.
type Subagent struct {
	ID             string    `json:"id"`
	PaneID         string    `json:"paneId"`
	Name           string    `json:"name"`
	Source         string    `json:"source,omitempty"`         // "hook", "transcript", or "pane"
	ChildPaneID    string    `json:"childPaneId,omitempty"`    // live child pane ID when source == "pane"
	TranscriptPath string    `json:"transcriptPath,omitempty"` // subagent transcript/log file if known
	StartedAt      time.Time `json:"startedAt,omitempty"`
}
