package renderer

import (
	"bright/internal/tui/value"
	"bright/internal/tui/views"
)

func (*cells) Measure(node views.ViewNode, avail value.Size, _ value.Theme) value.Size {
	return new(layouter).measure(&node, avail)
}

func (r *cells) Layout(root views.ViewNode, viewport value.Rect, _ value.Theme, focus value.NodeID) LayoutTree {
	l := layouter{viewport: viewport, focus: focus, boxes: r.boxes[:0]}
	if l.boxes == nil {
		l.boxes = make([]placed, 0, 256)
	}
	out := l.tree(&root)
	r.boxes, r.lent = nil, out.boxes
	return out
}

func (l *layouter) tree(root *views.ViewNode) LayoutTree {
	l.place(root, l.viewport, l.viewport, 0, "")
	return LayoutTree{boxes: l.boxes, viewport: l.viewport}
}

// frame is what padding and border take on each side.
func frame(n *views.ViewNode) views.Insets {
	in := n.Layout.Padding
	if n.Style.Border != "" {
		in = views.Insets{Top: in.Top + 1, Right: in.Right + 1, Bottom: in.Bottom + 1, Left: in.Left + 1}
	}
	return in
}

func inside(r value.Rect, in views.Insets) value.Rect {
	return value.Rect{X: r.X + in.Left, Y: r.Y + in.Top, W: max(0, r.W-in.Left-in.Right), H: max(0, r.H-in.Top-in.Bottom)}
}

func bounded(n, least, most int) int {
	if most > 0 {
		n = min(n, most)
	}
	return max(n, least)
}

// measure is the size that a node wants in the room that there is.
func (l *layouter) measure(n *views.ViewNode, avail value.Size) value.Size {
	from := len(l.spots)
	defer func() { l.spots = l.spots[:from] }()
	in, own := frame(n), &n.Layout
	room := inside(value.Rect{W: bounded(avail.W, 0, own.MaxW), H: bounded(avail.H, 0, own.MaxH)}, in).Size()
	var s value.Size
	switch n.Kind {
	case views.Runs:
		runs, _ := views.RunsOf(n.Content)
		s = textSize(runs, room.W)
	case views.Input:
		s = value.Size{W: room.W, H: 1}
	case views.Terminal:
		if t, ok := n.Content.(views.TerminalCells); ok {
			s = value.Size{W: t.Grid.W, H: t.Grid.H}
		}
	case views.Canvas:
		s = canvasSize(n.Content)
	case views.Overlay: // it takes no room of what is behind it
		return s
	case views.Grid:
		s = l.gridSize(n, room)
	case views.Wrap:
		for _, r := range l.wrapped(n, value.Rect{W: room.W, H: room.H}) {
			s = value.Size{W: max(s.W, r.X+r.W), H: max(s.H, r.Y+r.H)}
		}
	case views.Box:
		for i := range n.Children {
			c := &n.Children[i]
			s = grow(s, l.measure(c, room))
		}
	default: // Stack and Scroll
		s = l.stackSize(n, room)
	}
	s = value.Size{W: s.W + in.Left + in.Right, H: s.H + in.Top + in.Bottom}
	return value.Size{W: bounded(s.W, own.MinW, own.MaxW), H: bounded(s.H, own.MinH, own.MaxH)}
}

func grow(a, b value.Size) value.Size { return value.Size{W: max(a.W, b.W), H: max(a.H, b.H)} }

func canvasSize(p views.Payload) (s value.Size) {
	ops, _ := p.(views.CanvasOps)
	for _, m := range ops.Marks {
		s = grow(s, value.Size{W: m.X + width(m.Run.Text), H: m.Y + 1})
	}
	for _, l := range ops.Lines {
		s = grow(s, value.Size{W: max(l.X1, l.X2) + 1, H: max(l.Y1, l.Y2) + 1})
	}
	return s
}

func (l *layouter) stackSize(n *views.ViewNode, room value.Size) (s value.Size) {
	sideways, left := n.Layout.Horizontal, room
	for i := range n.Children {
		c := &n.Children[i]
		m := l.measure(c, left)
		if sideways {
			if m.W > 0 && s.W > 0 {
				m.W += n.Layout.Gap
			}
			s = value.Size{W: s.W + m.W, H: max(s.H, m.H)}
			left.W = max(0, room.W-s.W)
		} else {
			if m.H > 0 && s.H > 0 {
				m.H += n.Layout.Gap
			}
			s = value.Size{W: max(s.W, m.W), H: s.H + m.H}
		}
	}
	return s
}

// gridSize is what the tracks take together, and the most that a child wants across them.
func (l *layouter) gridSize(n *views.ViewNode, room value.Size) (s value.Size) {
	for i, r := range l.gridRects(n, value.Rect{W: room.W, H: room.H}) {
		if n.Layout.Horizontal {
			s = value.Size{W: max(s.W, r.X+r.W), H: max(s.H, l.measure(&n.Children[i], r.Size()).H)}
		} else {
			s = value.Size{W: max(s.W, l.measure(&n.Children[i], r.Size()).W), H: max(s.H, r.Y+r.H)}
		}
	}
	return s
}

// gridRects gives every child of a Grid its tracks. One without a size takes no gap either.
func (l *layouter) gridRects(n *views.ViewNode, r value.Rect) []value.Rect {
	long, across := r.H, r.W
	if n.Layout.Horizontal {
		long, across = r.W, r.H
	}
	tracks := n.Layout.Tracks
	for _, b := range n.Layout.Breaks {
		if long >= b.From {
			tracks = b.Tracks
		}
	}
	var few [24]int
	sizes := append(few[:0], make([]int, len(tracks))...)
	used, shares := 0, 0
	take := func(i, size int) {
		sizes[i] = size
		if size > 0 {
			used += size + n.Layout.Gap
		}
	}
	for i, t := range tracks {
		switch t.Kind {
		case views.Fixed:
			take(i, t.Size)
		case views.Percent:
			take(i, bounded(long*t.Size/100, t.Min, t.Max))
		case views.Share:
			shares += t.Size
			used += n.Layout.Gap
		case views.Content:
			if c, ok := childAt(n, i); ok && n.Layout.Horizontal {
				take(i, bounded(l.measure(c, value.Size{W: max(0, long-used), H: across}).W, t.Min, t.Max))
			} else if ok {
				take(i, bounded(l.measure(c, value.Size{W: across, H: max(0, long-used)}).H, t.Min, t.Max))
			}
		}
	}
	left := long - (used - n.Layout.Gap)
	for i, t := range tracks {
		if t.Kind == views.Share {
			sizes[i] = bounded(left*t.Size/shares, t.Min, t.Max)
			left, shares = left-sizes[i], shares-t.Size
		}
	}
	at, track, from := 0, 0, len(l.spots)
	for i := range n.Children {
		c := &n.Children[i]
		size, end := 0, min(len(sizes), track+max(1, c.Layout.Span))
		for ; track < end; track++ {
			if sizes[track] <= 0 {
				continue
			}
			if size > 0 {
				size += n.Layout.Gap
			}
			size += sizes[track]
		}
		if n.Layout.Horizontal {
			l.spots = append(l.spots, value.Rect{X: r.X + at, Y: r.Y, W: size, H: r.H})
		} else {
			l.spots = append(l.spots, value.Rect{X: r.X, Y: r.Y + at, W: r.W, H: size})
		}
		if size > 0 {
			at += size + n.Layout.Gap
		}
	}
	return l.spots[from:]
}

// childAt is the child that a track belongs to, when it has no other.
func childAt(n *views.ViewNode, track int) (*views.ViewNode, bool) {
	at := 0
	for i := range n.Children {
		c := &n.Children[i]
		if at == track && c.Layout.Span <= 1 {
			return c, true
		}
		at += max(1, c.Layout.Span)
	}
	return nil, false
}

func (l *layouter) wrapped(n *views.ViewNode, r value.Rect) []value.Rect {
	x, y, high, from := 0, 0, 0, len(l.spots)
	for i := range n.Children {
		c := &n.Children[i]
		s := l.measure(c, value.Size{W: r.W, H: r.H - y})
		if x > 0 && x+s.W > r.W {
			x, y, high = 0, y+high, 0
		}
		l.spots = append(l.spots, value.Rect{X: r.X + x, Y: r.Y + y, W: s.W, H: s.H})
		x, high = x+s.W+n.Layout.Gap, max(high, s.H)
	}
	return l.spots[from:]
}

type layouter struct {
	spots    []value.Rect // the places of children that are looked at now, as a stack
	boxes    []placed
	viewport value.Rect
	focus    value.NodeID
}

func (l *layouter) place(n *views.ViewNode, r, clip value.Rect, z int, fill string) {
	if n.Kind == views.Overlay {
		l.overlay(n, z+1)
		return
	}
	if n.Style.Fill != "" {
		fill = n.Style.Fill
	}
	clip = r.Clip(clip)
	l.boxes = append(l.boxes, placed{node: n, rect: r, clip: clip, z: z, fill: fill})
	if len(n.Children) == 0 || clip.Empty() {
		return
	}
	from := len(l.spots)
	for i, at := range l.rects(n, inside(r, frame(n))) {
		l.place(&n.Children[i], at, clip, z, fill)
	}
	l.spots = l.spots[:from]
}

func (l *layouter) rects(n *views.ViewNode, r value.Rect) []value.Rect {
	switch n.Kind {
	case views.Grid:
		return l.gridRects(n, r)
	case views.Wrap:
		return l.wrapped(n, r)
	case views.Stack, views.Scroll:
		return l.stacked(n, r)
	}
	from := len(l.spots)
	for range n.Children {
		l.spots = append(l.spots, r)
	}
	return l.spots[from:]
}

// stacked places children one after the other. A Scroll moves up as far as the node in focus needs.
func (l *layouter) stacked(n *views.ViewNode, r value.Rect) []value.Rect {
	x, y, from := r.X, r.Y, len(l.spots)
	if win, ok := n.Content.(views.Window); ok {
		y -= win.Top
	}
	for i := range n.Children {
		c := &n.Children[i]
		if n.Layout.Horizontal {
			w := min(l.measure(c, value.Size{W: max(0, r.X+r.W-x), H: r.H}).W, max(0, r.X+r.W-x))
			l.spots = append(l.spots, value.Rect{X: x, Y: r.Y, W: w, H: r.H})
			if w > 0 {
				x += w + n.Layout.Gap
			}
			continue
		}
		h := l.measure(c, r.Size()).H
		l.spots = append(l.spots, value.Rect{X: r.X, Y: y, W: r.W, H: h})
		if h > 0 {
			y += h + n.Layout.Gap
		}
	}
	out := l.spots[from:]
	if n.Kind != views.Scroll || l.focus == "" {
		return out
	}
	for i := range n.Children {
		c := &n.Children[i]
		if up := out[i].Y + out[i].H - (r.Y + r.H); up > 0 && c.Is(l.focus) {
			for j := range out {
				out[j].Y -= up
			}
		}
	}
	return out
}

// overlay stands in the middle of the whole window, as large as what is in it.
func (l *layouter) overlay(n *views.ViewNode, z int) {
	box := *n
	box.Kind = views.Box
	n = &box
	s := l.measure(n, l.viewport.Size())
	s = value.Size{W: min(s.W, l.viewport.W), H: min(s.H, l.viewport.H)}
	r := value.Rect{X: l.viewport.X + (l.viewport.W-s.W)/2, Y: l.viewport.Y + (l.viewport.H-s.H)/2, W: s.W, H: s.H}
	l.place(n, r, l.viewport, z, n.Style.Fill)
}
