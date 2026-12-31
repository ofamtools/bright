package checklists

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/checklisttree"
)

const untitledChecklistLabel = checklisttree.UntitledLabel

// DefaultStates returns the default ordered state list for a checklist.
func DefaultStates() []string { return checklisttree.DefaultStates() }

// ChecklistTitle returns a human-readable title for a checklist, displaying
// "Untitled checklist" when unnamed (never a raw internal ID).
func ChecklistTitle(rec domain.Record) string { return checklisttree.ChecklistTitle(rec) }

// IsChecklistUnnamed reports whether a checklist has no explicit name yet.
func IsChecklistUnnamed(rec domain.Record) bool { return checklisttree.IsChecklistUnnamed(rec) }

// ItemTitle returns the full human-readable text of a checklist item.
func ItemTitle(rec domain.Record) string { return checklisttree.ItemTitle(rec) }

// ParseStates extracts the ordered custom states defined on a checklist record,
// falling back to ["open", "done"] when unset or empty.
func ParseStates(rec domain.Record) []string { return checklisttree.ParseStates(rec) }

// ParseStatesInput parses a user-edited state list string (comma-, semicolon-,
// or arrow-separated) into deduplicated ordered state names.
func ParseStatesInput(raw string) []string { return checklisttree.ParseStatesInput(raw) }

// FormatStatesInput formats a checklist's states for inline editing without raw JSON.
func FormatStatesInput(states []string) string { return checklisttree.FormatStatesInput(states) }

// EffectiveState resolves an item's current state against its parent checklist's states.
func EffectiveState(item domain.Record, states []string) string {
	return checklisttree.EffectiveState(item, states)
}

// StateIndex returns the 0-based index of state inside states (case-insensitive), or -1.
func StateIndex(state string, states []string) int { return checklisttree.StateIndex(state, states) }

// NextState steps from current by delta through states, wrapping cleanly.
func NextState(current string, states []string, delta int) string {
	return checklisttree.NextState(current, states, delta)
}

// IsFinalState reports whether state is the terminal state of states.
func IsFinalState(state string, states []string) bool {
	return checklisttree.IsFinalState(state, states)
}

// HasCustomStates reports whether states differs from the default ["open", "done"].
func HasCustomStates(states []string) bool { return checklisttree.HasCustomStates(states) }

// StateGlyph is the mark of a state, and StateColorName its semantic palette token (never
// "focus"). Both go by the position of the state in the ordered states of its checklist.
func StateGlyph(state string, states []string) string { return checklisttree.StateGlyph(state, states) }

func StateColorName(state string, states []string) string {
	return checklisttree.StateColorName(state, states)
}

func byOrder(a, b domain.Record) int { return checklisttree.ByOrder(a, b) }
func childrenOf(items []domain.Record) map[string][]domain.Record {
	return checklisttree.ChildrenOf(items)
}
func orderItemTree(items []domain.Record) []domain.Record { return checklisttree.OrderItemTree(items) }
func recordsByID(items []domain.Record) map[string]domain.Record {
	return checklisttree.RecordsByID(items)
}
func itemDepth(rec domain.Record, byID map[string]domain.Record) int {
	return checklisttree.ItemDepth(rec, byID)
}
