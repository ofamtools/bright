// Package presenter answers what a view asks about records and about the session, so that views never
// compute and never see a record. A presenter is a value: a transition returns the next one and leaves the
// old one as it is. It holds no store and no clock, and it never waits.
package presenter

import "bright/internal/tui/value"

// ItemPresenter answers everything that a view may ask about one record.
type ItemPresenter interface {
	Ref() value.Ref
	Title() string
	Prop(name string) (PropertyView, bool)
	AllProperties() []PropertyView // every one, id and dates included
	Badges() []Badge
	Facts() value.Facts // in a collection also: focused, active, selected, begins, first, partial, depth, folded, hasChildren, lines, space
	Capabilities() []value.ActionID
}

// PropertyView is one property, ready to draw.
type PropertyView struct {
	Spec    value.Property
	Value   value.FieldValue
	Display string // text for people, never JSON and never a bare ID
	Tone    string // name of a theme token
	Control string // toggle, picker, ref, text, number or date; a view may choose another
}

// Badge is a property that stands out by its tone.
type Badge struct{ Property, Text, Tone string }

// CollectionPresenter answers for many. No method reads, writes or waits.
type CollectionPresenter interface {
	LoadState() value.LoadState
	Count() int                                              // after filter and folds
	Window(height int) (value.ScrollWindow, []ItemPresenter) // decorates only these rows
	Focused() (ItemPresenter, bool)
	Selected() []value.Ref
	Facts() value.Facts // atTop, atBottom, empty, filtering, problem
	Capabilities() []value.ActionID
	State() value.RegionState // what the host saves
	Transition(m value.UIMotion) (CollectionPresenter, []value.Op, []value.Effect)
}

// CompositePresenter is the second face of Split and Tabs.
type CompositePresenter interface {
	Parts() []PartView
	Part(name string) (CollectionPresenter, bool)
}

// PartView is one side or one tab.
type PartView struct {
	Name, Title, Tone string
	Count             int
	Active            bool
}

// FormPresenter answers for a record that is being edited.
type FormPresenter interface {
	Fields() []FormField
	Field(name string) (FormField, bool)
	Focused() (FormField, bool)
	Changes() []value.Field    // only what was touched; Null means cleared on purpose
	Missing() []value.Property // required and still without a value
	Facts() value.Facts        // dirty, complete, invalid
	Capabilities() []value.ActionID
	State() value.RegionState
	Transition(m value.UIMotion) (FormPresenter, []value.Op, []value.Effect)
}

// FormField is one property in a form.
type FormField struct {
	View             PropertyView
	Problem          string
	Focused, Touched bool
}

// Dataset is what a source answers: a record list, or a model of its own. The parent of a row stands
// somewhere above it.
type Dataset interface {
	Len() int
	Ref(i int) value.Ref
	Parent(i int) (int, bool)                      // for outlines; false at a root
	Value(i int, property string) value.FieldValue // for sort, filter and shape; formats nothing
	Item(i int) ItemPresenter                      // decorates one row
}

// Shape names the properties that a collection arranges its rows by. The zero value is a plain list with one
// line for each row.
type Shape struct {
	Find         string // the property that the filter looks in; "title" when empty
	Lines        string // how many lines a row has; one when it does not say
	Group        string // a new section begins where this property changes
	Heading      string // a section has a heading where this property is not empty
	HeadingLines int
	Gap          int  // empty lines above a section
	Sticky       bool // the first row in sight has the heading of its section again
	Scrolloff    int  // rows to keep in sight around the cursor
	Outline      OutlineRules
	Tall         TallRows
}

// OutlineRules say how an outline folds.
type OutlineRules struct {
	Closed bool   // a row is folded until State.Folded has it, and not the other way round
	Pinned string // a row with this property shows although the row above it is folded
}

func id(r value.Ref) value.NodeID {
	if r.Kind == "" {
		return value.NodeID(r.ID)
	}
	return value.NodeID(r.Kind + ":" + r.ID)
}

func flag(name string, on bool) value.Field { return value.Field{Name: name, Value: value.BoolOf(on)} }
