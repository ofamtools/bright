package domain

import "time"

// FieldChange represents a single property diff inside a record ChangeSet.
type FieldChange struct {
	Field   string
	Before  any
	After   any
	Added   bool
	Removed bool
}

// ChangeSet represents one audited event in a record's change/undo history.
type ChangeSet struct {
	Seq       int64
	Timestamp time.Time
	EventKind string
	Ref       Ref
	Summary   string
	Undone    bool
	Before    Record
	After     Record
	Changes   []FieldChange
}
