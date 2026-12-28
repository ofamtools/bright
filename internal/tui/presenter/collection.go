package presenter

import (
	"slices"
	"strings"

	"bright/internal/tui/value"
)

// collection is the one engine behind list, table and outline.
type collection struct {
	data    Dataset
	load    value.LoadState
	err     error
	state   value.RegionState
	shape   Shape
	tree    bool
	visible []int // the rows of data that show, in order
	at      int   // the cursor in visible
}

// NewList presents rows in the order of the source.
func NewList(rows value.Loaded[Dataset], st value.RegionState, shape Shape) CollectionPresenter {
	st.Sort = nil
	return newCollection(rows, st, shape, false)
}

// NewTable presents rows that State.Sort may reorder.
func NewTable(rows value.Loaded[Dataset], st value.RegionState, shape Shape) CollectionPresenter {
	return newCollection(rows, st, shape, false)
}

// NewOutline presents rows with their parents, as far as those are open.
func NewOutline(rows value.Loaded[Dataset], st value.RegionState, shape Shape) CollectionPresenter {
	st.Sort = nil
	return newCollection(rows, st, shape, true)
}

func newCollection(rows value.Loaded[Dataset], st value.RegionState, shape Shape, tree bool) collection {
	if shape.Find == "" {
		shape.Find = "title"
	}
	c := collection{data: rows.Value, load: rows.State, err: rows.Err, state: st.Clone(), shape: shape, tree: tree}
	c.arrange()
	return c
}

// arrange looks at every row, but makes none of them.
func (c *collection) arrange() {
	c.visible, c.at = nil, 0
	if c.data == nil {
		return
	}
	n := c.data.Len()
	found := c.found(n)
	shown := make([]bool, n)
	for i := range n {
		shown[i] = found == nil || found[i]
		if p, ok := c.parent(i); ok && found == nil {
			shown[i] = shown[p] && (c.open(p) || c.pinned(i))
		}
		if shown[i] {
			c.visible = append(c.visible, i)
		}
	}
	if len(c.state.Sort) > 0 {
		slices.SortStableFunc(c.visible, c.bySort)
	}
	c.at = c.clamp(c.state.At)
	if c.state.Cursor != "" {
		if at := slices.IndexFunc(c.visible, func(i int) bool { return id(c.data.Ref(i)) == c.state.Cursor }); at >= 0 {
			c.at = at
		}
	}
}

// found marks what the filter finds, with the rows above it in an outline. Without a filter it is nil.
func (c collection) found(n int) []bool {
	if c.state.Filter == "" {
		return nil
	}
	want, out := strings.ToLower(c.state.Filter), make([]bool, n)
	for i := range n {
		if !strings.Contains(strings.ToLower(c.data.Value(i, c.shape.Find).String()), want) {
			continue
		}
		out[i] = true
		for p, ok := c.parent(i); ok; p, ok = c.parent(p) {
			out[p] = true
		}
	}
	return out
}

func (c collection) bySort(a, b int) int {
	for _, o := range c.state.Sort {
		by := value.Compare(c.data.Value(a, o.Property), c.data.Value(b, o.Property))
		if o.Descending {
			by = -by
		}
		if by != 0 {
			return by
		}
	}
	return 0
}

func (c collection) clamp(n int) int { return max(0, min(n, len(c.visible)-1)) }

func (c collection) parent(i int) (int, bool) {
	if !c.tree {
		return 0, false
	}
	return c.data.Parent(i)
}

func (c collection) open(i int) bool {
	return slices.Contains(c.state.Folded, id(c.data.Ref(i))) == c.shape.Outline.Closed
}

func (c collection) pinned(i int) bool {
	return c.shape.Outline.Pinned != "" && c.data.Value(i, c.shape.Outline.Pinned).Holds()
}

func (c collection) depth(i int) (d int) {
	for p, ok := c.parent(i); ok; p, ok = c.parent(p) {
		d++
	}
	return d
}

// begins is true for the first row of a section.
func (c collection) begins(n int) bool {
	if c.shape.Group == "" {
		return false
	}
	group := func(n int) string { return c.data.Value(c.visible[n], c.shape.Group).String() }
	return n == 0 || group(n) != group(n-1)
}

// height is the lines of a row with the heading above it.
func (c collection) height(n int, first bool) int {
	h := 1
	if c.shape.Lines != "" {
		if lines, ok := c.data.Value(c.visible[n], c.shape.Lines).Int(); ok {
			h = max(1, int(lines))
		}
	}
	if c.begins(n) || first && c.shape.Sticky {
		if !first {
			h += c.shape.Gap
		}
		if c.shape.Heading == "" || c.data.Value(c.visible[n], c.shape.Heading).Holds() {
			h += c.shape.HeadingLines
		}
	}
	return h
}

func (c *collection) wrap(n, top int, partial bool) ItemPresenter {
	return row{c.data.Item(c.visible[n]), c, n, top, partial}
}

// facts are what only the collection knows about a row.
func (c collection) facts(n, top int, partial bool) value.Facts {
	i := c.visible[n]
	facts := append(make(value.Facts, 0, 12),
		flag("focused", n == c.at), flag("active", c.active(n)), flag("selected", len(c.state.Selected) > 0 && slices.Contains(c.state.Selected, c.data.Ref(i))),
		flag("begins", c.begins(n) || n == top && c.shape.Sticky), flag("first", n == top), flag("partial", partial),
	)
	if c.tree {
		child := false
		if i+1 < c.data.Len() {
			p, ok := c.data.Parent(i + 1)
			child = ok && p == i
		}
		facts = append(facts, value.Field{Name: "depth", Value: value.IntOf(c.depth(i))}, flag("hasChildren", child), flag("folded", !c.open(i)))
	}
	if c.shape.Tall.On {
		facts = append(facts, value.Field{Name: "lines", Value: value.IntOf(c.lines(n))}, value.Field{Name: "space", Value: value.IntOf(c.space(n))})
	}
	return facts
}

func (c collection) LoadState() value.LoadState { return c.load }
func (c collection) Count() int                 { return len(c.visible) }

// Window gives the rows that fit into height. When lines are left below them but too few for the next row,
// that row follows with the fact partial, so that a view may show its heading.
func (c collection) Window(height int) (value.ScrollWindow, []ItemPresenter) {
	if len(c.visible) == 0 || height <= 0 {
		return value.ScrollWindow{Total: len(c.visible), After: len(c.visible)}, nil
	}
	if c.shape.Tall.On {
		return c.tallWindow(height)
	}
	top := c.top(height)
	var out []ItemPresenter
	n, left, partial := top, height, false
	for ; n < len(c.visible) && left > 0; n++ {
		if left -= c.height(n, n == top); left < 0 && n > top {
			partial = true
			break
		}
		out = append(out, c.wrap(n, top, false))
	}
	win := value.ScrollWindow{First: top, Total: len(c.visible), Before: top, After: len(c.visible) - n}
	if partial {
		out = append(out, c.wrap(n, top, true))
	}
	return win, out
}

func (c collection) Focused() (ItemPresenter, bool) {
	if len(c.visible) == 0 {
		return nil, false
	}
	return c.wrap(c.at, -1, false), true
}

func (c collection) Selected() []value.Ref { return slices.Clone(c.state.Selected) }

func (c collection) Facts() value.Facts {
	out := value.Facts{
		flag("empty", len(c.visible) == 0), flag("atTop", c.at == 0),
		flag("atBottom", c.at >= len(c.visible)-1), flag("filtering", c.state.Filter != ""),
	}
	if c.err != nil {
		out = append(out, value.Field{Name: "problem", Value: value.TextOf(c.err.Error())})
	}
	return out
}

func (c collection) Capabilities() []value.ActionID {
	out := []value.ActionID{"list.filter"}
	if f, ok := c.Focused(); ok {
		out = append(out, f.Capabilities()...)
	}
	return out
}

// State names the row that the cursor is on now. While nothing is listed it keeps the one that it was on.
func (c collection) State() value.RegionState {
	s := c.state.Clone()
	if len(c.visible) > 0 {
		s.Cursor, s.At = id(c.data.Ref(c.visible[c.at])), c.at
	}
	return s
}

func toggle[T comparable](in []T, v T) []T {
	if n := slices.Index(in, v); n >= 0 {
		return slices.Delete(slices.Clone(in), n, n+1)
	}
	return append(slices.Clone(in), v)
}

func (c collection) Transition(m value.UIMotion) (CollectionPresenter, []value.Op, []value.Effect) {
	c.state = c.State()
	switch m.Kind {
	case value.MotionMove:
		switch {
		case m.Name == "section":
			c.at = c.bySections(m.By)
		case m.Name == "lines" && c.nudge(m.By, m.Height):
		default:
			c.at = c.clamp(c.at + m.By)
		}
		c.state = c.State()
	case value.MotionTo:
		c.state.Cursor = id(m.To)
		c.arrange()
	case value.MotionFold:
		c.state.Folded = toggle(c.state.Folded, id(m.To))
		c.arrange()
	case value.MotionMark:
		c.state.Selected = toggle(c.state.Selected, m.To)
	case value.MotionFilter:
		c.state.Filter, _ = m.Value.Text()
		c.arrange()
	case value.MotionSort:
		down := len(c.state.Sort) > 0 && c.state.Sort[0].Property == m.Name && !c.state.Sort[0].Descending
		c.state.Sort, c.state.Column = []value.Order{{Property: m.Name, Descending: down}}, m.Name
		c.arrange()
	}
	switch {
	case m.Height <= 0 || len(c.visible) == 0:
	case c.shape.Tall.On:
		c.settle(m.Height)
	default:
		c.state.Top = c.top(m.Height)
	}
	return c, nil, nil
}

// bySections is where the cursor stands after some steps from one first row of a section to the next.
func (c collection) bySections(steps int) int {
	step := 1
	if steps < 0 {
		step, steps = -1, -steps
	}
	at := c.at
	for i := at + step; i >= 0 && i < len(c.visible) && steps > 0; i += step {
		if c.begins(i) {
			at = i
			steps--
		}
	}
	return at
}

// top is the first row to show in lines, so that the cursor and the rows around it are in sight, the view
// moves as little as it can, and no space is left below the last row.
func (c collection) top(lines int) int {
	last := len(c.visible) - 1
	top := c.clamp(c.state.Top)
	pad := 0
	if lines > 2 {
		pad = max(0, min(c.shape.Scrolloff, (lines-1)/2))
	}
	for pad > 0 && !c.fits(max(0, c.at-pad), min(last, c.at+pad), lines) {
		pad--
	}
	end := min(last, c.at+pad)
	top = max(min(top, max(0, c.at-pad)), min(c.at, end-lines+1)) // a row has at least one line
	for top < c.at && !c.fits(top, end, lines) {
		top++
	}
	for top > 0 && c.fits(top-1, last, lines) {
		top--
	}
	return top
}

func (c collection) fits(from, to, lines int) bool {
	for n := from; n <= to; n++ {
		if lines -= c.height(n, n == from); lines < 0 {
			return false
		}
	}
	return true
}
