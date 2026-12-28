package value

import (
	"slices"
	"time"
)

type (
	NodeID   string // stable: the mount, the place in the view, the item key
	RegionID string
	ActionID string
	TraitID  string
	Facts    []Field // true statements about what is shown: atTop, empty, filtering
)

// Order is one column to sort by.
type Order struct {
	Property   string
	Descending bool
}

// RegionState is where the owner is in one region. The host saves it once for all pages.
type RegionState struct {
	Cursor    NodeID
	At        int    // the row of the cursor, for when the row itself is gone
	Column    string // the focused cell of a table
	Top       int    // first item in view
	TopLine   int    // first line in view, for tall rows
	Settled   NodeID // the row that tall rows were last scrolled for, and its number
	SettledAt int
	Tab       string // the active tab, or the active side of a split
	Folded    []NodeID
	Selected  []Ref
	Filter    string
	Sort      []Order
	Draft     []Field // unsaved input; Null, Empty and Absent stay apart
}

// Clone is a copy that shares nothing.
func (s RegionState) Clone() RegionState {
	s.Folded, s.Selected = slices.Clone(s.Folded), slices.Clone(s.Selected)
	s.Sort, s.Draft = slices.Clone(s.Sort), slices.Clone(s.Draft)
	return s
}

// RegionVersion says whether a presenter is still good: compare with ==.
type RegionVersion struct {
	Session   uint64 // RegionState changed
	Persisted uint64 // the records that the source reads, or the definitions
	Runtime   uint64 // a live value, or a relative time such as "3m ago"
}

// ScopeRef is what keys, clicks and actions see at a place of the screen.
type ScopeRef struct {
	Ref      Ref
	Property string
	Trait    TraitID
}

// StateSnapshot is the session, frozen for one frame.
type StateSnapshot struct {
	Now      time.Time
	Viewport Size
	Page     string
	Focus    []NodeID
	Scope    ScopeRef
}

// UIMotion is one step inside a presenter.
type UIMotion struct {
	Kind   MotionKind
	By     int
	To     Ref
	Name   string // a field, a column, a tab, a side, "section" to move by sections, or "lines" to scroll through a tall row first
	Value  FieldValue
	Height int // lines the region has; 0 leaves the scroll position alone
}

// MotionKind is what a UIMotion does.
type MotionKind uint8

const (
	MotionMove   MotionKind = iota + 1 // by a number of rows
	MotionTo                           // to one row or field
	MotionFold                         // open or close
	MotionMark                         // select or not
	MotionFilter                       // Value is the text
	MotionSort                         // Name is the column
	MotionSwitch                       // Name is the tab or the side
	MotionSet                          // Value is the new input
	MotionSubmit                       // hand the changes over
)

// Op is sealed: a change of a record that a presenter proposes. The host hands it to whoever may write.
type Op interface{ op() }

// OpPatch sets properties of one record.
type OpPatch struct {
	Ref Ref
	Set []Field
}

func (OpPatch) op() {}

// Effect asks for an action. The presenter never runs it.
type Effect struct{ Call Call }

// Call is an action with its arguments.
type Call struct {
	Action ActionID
	Args   []Field
}

// Binding is a key as a view or a trait declares it.
type Binding struct {
	Keys   []string
	When   string
	Action ActionID
}
