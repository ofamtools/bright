// Package appstate holds the session of one window: what has the focus, what keys and actions act on, where
// the owner is in each region, and what is open over the page. Records come through a port, so it knows no
// store, no page and no noun.
package appstate

import (
	"context"
	"time"

	"bright/internal/tui/value"
)

// AppState is all that a view may ask or change. Answers are copies.
type AppState interface {
	Read(ref value.Ref) value.Loaded[value.Record]
	Query(q Query) value.Loaded[RecordList]
	Mutate(ctx context.Context, cmd Command) (Receipt, error)
	Focus() FocusPath
	SetFocus(path FocusPath) error
	Scope() value.ScopeRef
	SetScope(scope value.ScopeRef) error
	RegionState(id value.RegionID) value.RegionState
	Snapshot() Snapshot
	Watch(ctx context.Context, sel Selector) <-chan StateChange
}

// Command is sealed: a stored change, or a change of the session.
type Command interface{ command() }

// CommitCommand changes records.
type CommitCommand struct {
	Actor   Actor
	Summary string
	Ops     []value.Op
}

// RegionCommand replaces the state of one region.
type RegionCommand struct {
	Region value.RegionID
	Next   value.RegionState
}

// OverlayCommand opens something over the page.
type OverlayCommand struct {
	Push *OverlayEntry // nil closes the top one
}

func (CommitCommand) command()  {}
func (RegionCommand) command()  {}
func (OverlayCommand) command() {}

type (
	Actor       string
	ChangeSetID int64
	Scope       string // a noun, or one record as "kind:id"
	FocusPath   []value.NodeID
)

// Receipt says what became of a command.
type Receipt struct {
	Change ChangeSetID // zero for a change of the session only
	Undo   bool
}

// Epoch is how far the records of a scope are. All scopes count with the counter of the store.
type Epoch struct {
	Scope  Scope
	Number int64
}

// OverlayEntry is one thing that is open over the page.
type OverlayEntry struct {
	View  string
	Scope value.ScopeRef
}

// Snapshot is the session, frozen for one frame. View is what views.Bind takes.
type Snapshot struct {
	View     value.StateSnapshot
	Overlays []OverlayEntry // the top one is the last
	Versions []Epoch        // of each noun that changed since the start, by name
}

// The regions that Watch names for changes that are not of one region.
const (
	FocusRegion    value.RegionID = "session.focus"
	ScopeRegion    value.RegionID = "session.scope"
	OverlaysRegion value.RegionID = "session.overlays"
)

// Selector says what to watch. An empty one watches everything.
type Selector struct {
	Regions []value.RegionID
	Scopes  []Scope
}

// StateChange is what changed since the last one that was received.
type StateChange struct {
	Regions []value.RegionID
	Epochs  []Epoch
}

// Query asks for the records of a noun.
type Query struct {
	Kind, Search string
	Where        []Condition
	Sort         []value.Order
	Limit        int
}

// Condition is one of the operators of domain.QueryOps. Value is absent for those that need none.
type Condition struct {
	Property, Op string
	Value        value.FieldValue
}

// RecordList is an answer, and how far the noun was when it was read.
type RecordList struct {
	Records []value.Record
	Epoch   Epoch
}

// Records is the port to where records are kept.
type Records interface {
	Read(ref value.Ref) value.Loaded[value.Record]
	Query(q Query) value.Loaded[RecordList]
	Commit(ctx context.Context, cmd CommitCommand) (Receipt, error)
	// Subscribe tells of each record that changed, from any goroutine.
	Subscribe(changed func(ref value.Ref, epoch int64))
}

// Frame is what only the window knows.
type Frame struct {
	Now      time.Time
	Viewport value.Size
	Page     string
}
