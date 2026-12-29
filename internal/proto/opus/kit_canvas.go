package opus

import (
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	bold      = vt.AttrBold
	italic    = vt.AttrItalic
	underline = vt.AttrUnderline
)

// span is a run of text in one style.
type span struct {
	text string
	fg   vt.Color
	attr vt.Attr
}

func tx(s string, fg vt.Color) span { return span{text: s, fg: fg} }
func bo(s string, fg vt.Color) span { return span{text: s, fg: fg, attr: bold} }

func spansWidth(spans []span) int {
	n := 0
	for _, s := range spans {
		n += width(s.text)
	}
	return n
}

// canvas is a clipped region with its own origin. Text keeps the background
// already painted beneath it, so rows are washed once and written on freely.
type canvas struct {
	scr  *render.Screen
	area render.Rect
	live bool
}

func newCanvas(s *render.Screen, r render.Rect, live bool) canvas {
	return canvas{scr: s, area: r, live: live}
}

func (c canvas) w() int     { return c.area.W }
func (c canvas) h() int     { return c.area.H }
func (c canvas) isOn() bool { return c.live }

// sub returns the part of a region that lies inside c.
func (c canvas) sub(x, y, w, h int) canvas {
	x, y = min(max(x, 0), c.area.W), min(max(y, 0), c.area.H)
	w, h = min(max(w, 0), c.area.W-x), min(max(h, 0), c.area.H-y)
	return canvas{scr: c.scr, area: render.Rect{X: c.area.X + x, Y: c.area.Y + y, W: w, H: h}, live: c.live}
}

func (c canvas) inset(dx, dy int) canvas {
	return c.sub(dx, dy, c.area.W-2*dx, c.area.H-2*dy)
}

// quiet is c without the keyboard: no hardware cursor.
func (c canvas) quiet() canvas {
	c.live = false
	return c
}

func (c canvas) fill(bg vt.Color) { c.wash(0, 0, c.area.W, c.area.H, bg) }

// wash paints a blank block of background.
func (c canvas) wash(x, y, w, h int, bg vt.Color) {
	c.scr.FillRect(c.sub(x, y, w, h).area, ' ', vt.ColorDefault, bg, 0)
}

// dim fades everything already drawn towards bg, for content behind an overlay.
func (c canvas) dim(bg vt.Color, percent int) {
	for y := range c.area.H {
		for x := range c.area.W {
			cell := c.scr.CellAt(c.area.X+x, c.area.Y+y)
			cell.FG, cell.BG = mix(cell.FG, bg, percent), mix(cell.BG, bg, percent)
			cell.Attrs = 0
			c.scr.SetCell(c.area.X+x, c.area.Y+y, cell)
		}
	}
}

func (c canvas) cell(x, y int, r rune, fg vt.Color, attr vt.Attr) {
	if x < 0 || y < 0 || x >= c.area.W || y >= c.area.H {
		return
	}
	bg := c.scr.CellAt(c.area.X+x, c.area.Y+y).BG
	c.scr.SetCell(c.area.X+x, c.area.Y+y, vt.Cell{Rune: r, FG: fg, BG: bg, Attrs: attr, Width: uint8(max(runewidth.RuneWidth(r), 0))})
}

// put writes s in at most limit cells, with an ellipsis when it is cut, and
// returns the column after it.
func (c canvas) put(x, y, limit int, s string, fg vt.Color, attr vt.Attr) int {
	limit = min(limit, c.area.W-x)
	if x < 0 || y < 0 || y >= c.area.H || limit <= 0 {
		return x
	}
	for _, r := range cut(s, limit) {
		if r == '\n' || r == '\t' {
			r = ' '
		}
		w := runewidth.RuneWidth(r)
		if w <= 0 {
			continue
		}
		c.cell(x, y, r, fg, attr)
		if w == 2 {
			bg := c.scr.CellAt(c.area.X+x, c.area.Y+y).BG
			c.scr.SetCell(c.area.X+x+1, c.area.Y+y, vt.Cell{FG: fg, BG: bg, Attrs: attr})
		}
		x += w
	}
	return x
}

func (c canvas) text(x, y int, s string, fg vt.Color) int { return c.put(x, y, c.area.W, s, fg, 0) }
func (c canvas) bold(x, y int, s string, fg vt.Color) int { return c.put(x, y, c.area.W, s, fg, bold) }

// spans writes styled runs one after another inside limit cells.
func (c canvas) spans(x, y, limit int, spans ...span) int {
	end := min(x+limit, c.area.W)
	for _, s := range spans {
		x = c.put(x, y, end-x, s.text, s.fg, s.attr)
	}
	return x
}

// right writes spans so that they end just before column end, and returns where they start.
func (c canvas) right(end, y int, spans ...span) int {
	x := max(end-spansWidth(spans), 0)
	c.spans(x, y, end-x, spans...)
	return x
}

func (c canvas) center(y int, spans ...span) {
	x := max((c.area.W-spansWidth(spans))/2, 0)
	c.spans(x, y, c.area.W-x, spans...)
}

// pill is a padded label on its own background.
func (c canvas) pill(x, y int, s string, fg, bg vt.Color, attr vt.Attr) int {
	w := width(s) + 2
	if x < 0 || x+w > c.area.W {
		return x
	}
	c.wash(x, y, w, 1, bg)
	c.put(x+1, y, w-2, s, fg, attr)
	return x + w
}

func (c canvas) hline(x, y, w int, r rune, fg vt.Color) {
	for i := range max(w, 0) {
		c.cell(x+i, y, r, fg, 0)
	}
}

func (c canvas) vline(x, y, h int, r rune, fg vt.Color) {
	for i := range max(h, 0) {
		c.cell(x, y+i, r, fg, 0)
	}
}

// frame draws a rounded border around c and returns the inside.
func (c canvas) frame(fg vt.Color) canvas {
	if c.area.W < 2 || c.area.H < 2 {
		return c
	}
	r, b := c.area.W-1, c.area.H-1
	c.hline(1, 0, r-1, '─', fg)
	c.hline(1, b, r-1, '─', fg)
	c.vline(0, 1, b-1, '│', fg)
	c.vline(r, 1, b-1, '│', fg)
	c.cell(0, 0, '╭', fg, 0)
	c.cell(r, 0, '╮', fg, 0)
	c.cell(0, b, '╰', fg, 0)
	c.cell(r, b, '╯', fg, 0)
	return c.inset(1, 1)
}

// meter is a horizontal bar with eighth-cell precision on a tinted track.
func (c canvas) meter(x, y, w int, frac float64, fg, track vt.Color) {
	w = min(w, c.area.W-x)
	if w <= 0 {
		return
	}
	c.wash(x, y, w, 1, track)
	eighths := int(min(max(frac, 0), 1)*float64(w*8) + 0.5)
	for i := range w {
		if n := min(eighths-i*8, 8); n > 0 {
			c.cell(x+i, y, []rune("▏▎▍▌▋▊▉█")[n-1], fg, 0)
		}
	}
}

// rail is a thin progress line, light enough to repeat on every row.
func (c canvas) rail(x, y, w int, frac float64, fg, track vt.Color) {
	c.hline(x, y, w, '━', track)
	c.hline(x, y, int(min(max(frac, 0), 1)*float64(w)+0.5), '━', fg)
}

// spark draws the newest values that fit, right-aligned, against a fixed top.
func (c canvas) spark(x, y, w int, vals []int, top int, fg vt.Color) {
	vals = vals[max(len(vals)-w, 0):]
	x += w - len(vals)
	for i, v := range vals {
		c.cell(x+i, y, []rune("▁▂▃▄▅▆▇█")[min(max(v*8/max(top, 1), 0), 7)], fg, 0)
	}
}

// scrollbar marks which part of total is visible, and draws nothing when all is.
func (c canvas) scrollbar(x, top, shown, total int, fg, track vt.Color) {
	if total <= shown || c.area.H == 0 {
		return
	}
	size := max(c.area.H*shown/total, 1)
	at := (c.area.H - size) * top / max(total-shown, 1)
	c.vline(x, 0, c.area.H, '│', track)
	c.vline(x, at, size, '┃', fg)
}

func (c canvas) caret(x, y int) {
	if c.live && x >= 0 && y >= 0 && x < c.area.W && y < c.area.H {
		c.scr.SetCursor(c.area.X+x, c.area.Y+y, true)
	}
}

func width(s string) int { return runewidth.StringWidth(s) }

func cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return runewidth.Truncate(s, w, "…")
}

// mix moves a towards b by percent.
func mix(a, b vt.Color, percent int) vt.Color {
	if a.IsDefault() || b.IsDefault() || a.IsIndexed() || b.IsIndexed() {
		return b
	}
	ar, ag, ab := a.Components()
	br, bg, bb := b.Components()
	blend := func(x, y uint8) uint8 { return uint8((int(x)*(100-percent) + int(y)*percent) / 100) }
	return vt.RGB(blend(ar, br), blend(ag, bg), blend(ab, bb))
}

func boldIf(on bool) vt.Attr {
	if on {
		return bold
	}
	return 0
}
