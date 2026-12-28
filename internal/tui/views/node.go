package views

import (
	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
)

// NodeKind is closed: whatever a feature needs is put together from these ten.
type NodeKind uint8

const (
	Box      NodeKind = iota + 1 // border, padding and fill; its children lie over each other
	Stack                        // children in a row or a column
	Wrap                         // children that flow to the next line
	Grid                         // tracks: fixed, share, percent or content; a split is a Grid
	Scroll                       // a window over tall content
	Overlay                      // a layer that keeps the focus inside
	Runs                         // styled text
	Input                        // one editable text
	Terminal                     // cells of a running program
	Canvas                       // drawn by Go: commit graph, chart
)

// ViewNode is one node of a tree that is ready to be laid out.
type ViewNode struct {
	ID         value.NodeID // its place in the view
	Key        string       // of the row that the place is repeated for
	Kind       NodeKind
	Layout     Layout
	Style      value.Style     // names of theme tokens, never colors
	Traits     []value.TraitID // records, open to everyone; never changed
	Scope      value.ScopeRef  // what keys, clicks and actions see here
	ThemeScope string
	Content    Payload
	Children   []ViewNode
}

// Name tells a node from all others: its place, and the key of its row.
func (n *ViewNode) Name() value.NodeID {
	if n.Key == "" {
		return n.ID
	}
	return n.ID + value.NodeID("#"+n.Key)
}

// Is compares the name without making it.
func (n *ViewNode) Is(name value.NodeID) bool {
	path, key := splitID(name)
	return name != "" && string(n.ID) == path && n.Key == key
}

type Layout struct {
	Horizontal             bool
	Gap                    int // between children; one without a size takes no gap either
	Span                   int // tracks of a Grid that it covers; 0 is one
	Padding                Insets
	Tracks                 []Track
	Breaks                 []Breakpoint // the last one that fits replaces Tracks
	MinW, MaxW, MinH, MaxH int
}

type TrackKind uint8

const (
	Fixed   TrackKind = iota // Size cells; none hides the child
	Share                    // a part of what is left, by Size
	Percent                  // of the whole Grid, by Size
	Content                  // as much as the child needs
)

type Track struct {
	Kind           TrackKind
	Size, Min, Max int
}

// Breakpoint holds the tracks of a Grid that is at least From long.
type Breakpoint struct {
	From   int
	Tracks []Track
}

type Insets struct{ Top, Right, Bottom, Left int }

// Payload is sealed: a leaf or a Scroll has exactly one, the others have none.
type Payload interface{ payload() }

type TextRuns struct{ Runs []TextRun }

// RunsOf is the text of a leaf, and false for a node of another kind.
func RunsOf(p Payload) ([]TextRun, bool) {
	switch p := p.(type) {
	case *TextRuns: // Bind makes many at once
		return p.Runs, true
	case TextRuns:
		return p.Runs, true
	}
	return nil, false
}

// TextRun is a piece of one line, or of more when Wrap is set. One that is too long ends with "…", or is
// just cut. One that repeats fills the line.
type TextRun struct {
	Text              string
	Style             value.Style
	Target            value.ScopeRef
	Cut, Wrap, Repeat bool
}

type InputModel struct {
	Text        string
	Cursor      int // a rune of Text
	Placeholder string
	Secret      bool
}

type TerminalCells struct{ Grid value.CellGrid }

// CanvasOps is what a CanvasFunc drew. When nothing is registered under Name, the host draws there itself.
type CanvasOps struct {
	Name  string
	Lines []CanvasLine
	Marks []CanvasMark
}

type CanvasLine struct {
	X1, Y1, X2, Y2 int
	Style          value.Style
}

type CanvasMark struct {
	X, Y   int
	Run    TextRun
	Target value.ScopeRef
}

// Window is the payload of a Scroll: which items its children are.
type Window struct{ value.ScrollWindow }

func (TextRuns) payload()      {}
func (InputModel) payload()    {}
func (TerminalCells) payload() {}
func (CanvasOps) payload()     {}
func (Window) payload()        {}

// CanvasFunc draws rows into a size. The height is that of the last frame.
type CanvasFunc func(rows presenter.CollectionPresenter, size value.Size) CanvasOps
