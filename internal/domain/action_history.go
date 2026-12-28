package domain

import "time"

// ActionHistoryEntry records a single invoked action with its arguments and context.
type ActionHistoryEntry struct {
	ID, ActionID, ArgsJSON, Surface, Status, Message, PaneID, TaskID, ProjectID string
	RanAt                                                                       time.Time
	DurationMs                                                                  int64
}
