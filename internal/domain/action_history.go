package domain

import "time"

// ActionHistoryEntry records a single invoked action with its arguments and context.
type ActionHistoryEntry struct {
	ID, ActionID, ArgsJSON, Surface, Status, Message, PaneID, TaskID, ProjectID string
	Page, FromPage, FocusedKind, FocusedID, Origin                              string
	RanAt                                                                       time.Time
	DurationMs                                                                  int64
}

// ActionHistoryFilter narrows action_history queries by search text, surface, page, or origin.
type ActionHistoryFilter struct {
	Query   string
	Surface string
	Page    string
	Origin  string
	Limit   int
}
