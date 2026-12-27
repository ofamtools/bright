package renderer

import (
	"iter"

	"github.com/mattn/go-runewidth"

	"bright/internal/tui/value"
	"bright/internal/tui/views"
)

// painter draws one layer into a grid that shows region.
type painter struct {
	grid   value.CellGrid
	region value.Rect
	colors map[string]value.Color
	theme  value.Theme
	focus  value.NodeID
}

func (cells) Paint(tree LayoutTree, region value.Rect, theme value.Theme, focus value.NodeID) value.CellGrid {
	return newPainter(region, theme, focus).paint(tree.layer(0, region))
}

func (cells) PaintLayer(tree LayoutTree, layer int, theme value.Theme, focus value.NodeID) (value.Rect, value.CellGrid) {
	for first := range tree.layer(layer, tree.Viewport()) {
		return first.clip, newPainter(first.clip, theme, focus).paint(tree.layer(layer, first.clip))
	}
	return value.Rect{}, value.CellGrid{}
}

func newPainter(region value.Rect, theme value.Theme, focus value.NodeID) *painter {
	grid := value.CellGrid{W: max(0, region.W), H: max(0, region.H)}
	grid.Cells = make([]value.Cell, grid.W*grid.H)
	return &painter{grid: grid, region: region, colors: map[string]value.Color{}, theme: theme, focus: focus}
}

func (p *painter) paint(boxes iter.Seq[placed]) value.CellGrid {
	blank := value.Cell{Rune: ' ', Bg: p.color("bg")}
	for i := range p.grid.Cells {
		p.grid.Cells[i] = blank
	}
	for b := range boxes {
		p.box(b)
	}
	return p.grid
}

func (p *painter) color(token string) value.Color {
	if token == "" {
		return 0
	}
	c, ok := p.colors[token]
	if !ok {
		c = p.theme.Color(token)
		p.colors[token] = c
	}
	return c
}

func (p *painter) set(x, y int, clip value.Rect, c value.Cell) {
	if clip.Contains(x, y) {
		p.grid.Cells[(y-p.region.Y)*p.grid.W+x-p.region.X] = c
	}
}

func (p *painter) box(b placed) {
	bg := p.color("bg")
	if b.fill != "" {
		bg = p.color(b.fill)
	}
	if b.node.Style.Fill != "" {
		for y := b.clip.Y; y < b.clip.Y+b.clip.H; y++ {
			for x := b.clip.X; x < b.clip.X+b.clip.W; x++ {
				p.set(x, y, b.clip, value.Cell{Rune: ' ', Fg: p.color("text"), Bg: bg})
			}
		}
	}
	p.border(b, bg)
	switch c := b.node.Content.(type) {
	case views.TextRuns:
		for _, t := range flow(c.Runs, b.rect) {
			p.text(t.rect.X, t.rect.Y, t.text, t.style, bg, b.clip)
		}
	case views.InputModel:
		text, _ := inputLine(c, b.rect.W)
		style := value.Style{Tone: "text"}
		if text == "" {
			text, style.Tone = fitted(c.Placeholder, b.rect.W, false), "muted"
		}
		p.text(b.rect.X, b.rect.Y, text, style, bg, b.clip)
	case views.TerminalCells:
		for y := range c.Grid.H {
			for x := range c.Grid.W {
				p.set(b.rect.X+x, b.rect.Y+y, b.clip, c.Grid.At(x, y))
			}
		}
	case views.CanvasOps:
		p.canvas(b, c, bg)
	}
}

func (p *painter) text(x, y int, text string, st value.Style, bg value.Color, clip value.Rect) {
	cell := value.Cell{Fg: p.color(st.Tone), Bg: bg, Attrs: st.Attrs()}
	for _, r := range text {
		if r == '\t' {
			r = ' '
		}
		w := runewidth.RuneWidth(r)
		if w <= 0 {
			continue
		}
		cell.Rune = r
		p.set(x, y, clip, cell)
		if w == 2 {
			cell.Rune = 0
			p.set(x+1, y, clip, cell)
		}
		x += w
	}
}

var borders = map[string][6]rune{
	"rounded": {'╭', '╮', '╰', '╯', '─', '│'},
	"heavy":   {'┏', '┓', '┗', '┛', '━', '┃'},
}

func (p *painter) border(b placed, bg value.Color) {
	set, ok := borders[b.node.Style.Border]
	r := b.rect
	if !ok || r.W < 2 || r.H < 2 {
		return
	}
	cell := value.Cell{Fg: p.color(b.node.Style.Tone), Bg: bg, Attrs: b.node.Style.Attrs()}
	if b.node.ID == p.focus && p.focus != "" {
		cell.Fg = p.color("focus")
	}
	put := func(x, y int, r rune) { cell.Rune = r; p.set(x, y, b.clip, cell) }
	right, bottom := r.X+r.W-1, r.Y+r.H-1
	for x := r.X + 1; x < right; x++ {
		put(x, r.Y, set[4])
		put(x, bottom, set[4])
	}
	for y := r.Y + 1; y < bottom; y++ {
		put(r.X, y, set[5])
		put(right, y, set[5])
	}
	put(r.X, r.Y, set[0])
	put(right, r.Y, set[1])
	put(r.X, bottom, set[2])
	put(right, bottom, set[3])
}

// canvas draws straight lines, and then the marks on them.
func (p *painter) canvas(b placed, ops views.CanvasOps, bg value.Color) {
	for _, l := range ops.Lines {
		cell := value.Cell{Rune: '─', Fg: p.color(l.Style.Tone), Bg: bg, Attrs: l.Style.Attrs()}
		if l.X1 == l.X2 {
			cell.Rune = '│'
		}
		for y := min(l.Y1, l.Y2); y <= max(l.Y1, l.Y2); y++ {
			for x := min(l.X1, l.X2); x <= max(l.X1, l.X2); x++ {
				if y == l.Y1 && l.X1 != l.X2 || x == l.X2 { // a line with a corner goes sideways first
					p.set(b.rect.X+x, b.rect.Y+y, b.clip, cell)
				}
			}
		}
	}
	for _, m := range ops.Marks {
		p.text(b.rect.X+m.X, b.rect.Y+m.Y, m.Run.Text, m.Run.Style, bg, b.clip)
	}
}
