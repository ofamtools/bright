// Package renderer turns a tree of nodes into boxes and boxes into cells, in two passes. It keeps nothing
// between two calls, and it does not know what a node is about.
package renderer

import (
	"iter"
	"slices"

	"bright/internal/tui/value"
	"bright/internal/tui/views"
)

type Renderer interface {
	Measure(node views.ViewNode, avail value.Size, theme value.Theme) value.Size
	Layout(root views.ViewNode, viewport value.Rect, theme value.Theme, focus value.NodeID) LayoutTree
	Paint(tree LayoutTree, region value.Rect, theme value.Theme, focus value.NodeID) value.CellGrid
	PaintLayer(tree LayoutTree, layer int, theme value.Theme, focus value.NodeID) (value.Rect, value.CellGrid)
	HitTest(tree LayoutTree, x, y int) (Hit, bool)
	Cursor(tree LayoutTree, focus value.NodeID) (value.CursorSpec, bool)
	Export(tree LayoutTree, theme value.Theme, format ExportFormat) ([]byte, error)
}

// Hit is what lies under a cell.
type Hit struct {
	Node  value.NodeID
	Scope value.ScopeRef
	X, Y  int // inside the node
}

type cells struct{}

// New is a renderer. All of them are the same.
func New() Renderer { return cells{} }

// placed is a node with its place. What it may paint on is clip.
type placed struct {
	node       *views.ViewNode // only read
	rect, clip value.Rect
	z          int
	fill       string // the token behind it
}

// LayoutTree is every node with its place, each one behind what it lies on.
type LayoutTree struct {
	boxes    []placed
	viewport value.Rect
}

// Placed is a node as others see it: where it is and what it stands for.
type Placed struct {
	Node   value.NodeID
	Kind   views.NodeKind
	Rect   value.Rect
	Layer  int
	Scope  value.ScopeRef
	Traits []value.TraitID
	Canvas string // the name of a Canvas
}

// Layers is how many layers there are, the page itself included.
func (t LayoutTree) Layers() int {
	n := 1
	for _, b := range t.boxes {
		n = max(n, b.z+1)
	}
	return n
}

// Viewport is the area that the tree was made for.
func (t LayoutTree) Viewport() value.Rect { return t.viewport }

// layer are the boxes of one layer that show in a region, cut to it.
func (t LayoutTree) layer(z int, region value.Rect) iter.Seq[placed] {
	return func(yield func(placed) bool) {
		for _, b := range t.boxes {
			if b.clip = b.clip.Clip(region); b.z == z && !b.clip.Empty() && !yield(b) {
				return
			}
		}
	}
}

// Boxes are all nodes that have a place, from the back to the front.
func (t LayoutTree) Boxes() iter.Seq[Placed] {
	return func(yield func(Placed) bool) {
		for i := range t.boxes {
			b := &t.boxes[i]
			if b.clip.Empty() {
				continue
			}
			p := Placed{Node: b.node.ID, Kind: b.node.Kind, Rect: b.rect, Layer: b.z, Scope: b.node.Scope, Traits: slices.Clone(b.node.Traits)}
			if ops, ok := b.node.Content.(views.CanvasOps); ok {
				p.Canvas = ops.Name
			}
			if !yield(p) {
				return
			}
		}
	}
}

// PlacedText is one piece of text as it stands on the screen.
type PlacedText struct {
	Rect value.Rect
	Text string
}

// Texts are the texts that Paint draws, piece by piece.
func (t LayoutTree) Texts() iter.Seq[PlacedText] {
	return func(yield func(PlacedText) bool) {
		for _, b := range t.boxes {
			runs, ok := b.node.Content.(views.TextRuns)
			if !ok || b.clip.Empty() {
				continue
			}
			for _, p := range flow(runs.Runs, b.rect) {
				if p.rect.Clip(b.clip) == p.rect && !p.repeat && !yield(PlacedText{p.rect, p.text}) {
					return
				}
			}
		}
	}
}

// Tones are the names of the colors that the tree needs from a theme, each once.
func (t LayoutTree) Tones() []string {
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, b := range t.boxes {
		add(b.node.Style.Tone)
		add(b.node.Style.Fill)
		switch c := b.node.Content.(type) {
		case views.TextRuns:
			for _, r := range c.Runs {
				add(r.Style.Tone)
			}
		case views.CanvasOps:
			for _, l := range c.Lines {
				add(l.Style.Tone)
			}
			for _, m := range c.Marks {
				add(m.Run.Style.Tone)
			}
		}
	}
	return out
}

func (cells) HitTest(tree LayoutTree, x, y int) (Hit, bool) { return tree.hit(x, y) }

func (cells) Cursor(tree LayoutTree, focus value.NodeID) (value.CursorSpec, bool) {
	return tree.cursor(focus)
}

func (t LayoutTree) hit(x, y int) (Hit, bool) {
	best, top := -1, -1
	for i, b := range t.boxes {
		if b.z >= top && b.node.Scope.Trait != "" && b.clip.Contains(x, y) {
			best, top = i, b.z
		}
	}
	if best < 0 {
		return Hit{}, false
	}
	b := t.boxes[best]
	return Hit{Node: b.node.ID, Scope: b.node.Scope, X: x - b.rect.X, Y: y - b.rect.Y}, true
}

func (t LayoutTree) cursor(focus value.NodeID) (value.CursorSpec, bool) {
	for _, b := range t.boxes {
		if in, ok := b.node.Content.(views.InputModel); ok && b.node.ID == focus && !b.clip.Empty() {
			_, at := inputLine(in, b.rect.W)
			return value.CursorSpec{X: b.rect.X + at, Y: b.rect.Y, Shape: "bar"}, true
		}
	}
	return value.CursorSpec{}, false
}
