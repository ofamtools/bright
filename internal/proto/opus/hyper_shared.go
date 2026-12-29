package opus

import (
	"fmt"
	"math"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// titled draws a labelled separator and returns the region below it. The line
// is heavy when the region has focus, so focus shows without colour too.
func titled(c canvas, title string, focused bool, p render.Palette, note ...span) canvas {
	r, fg, name := '─', p.Border, tx(title, p.TextDim)
	if focused {
		r, fg, name = '━', p.Focus, bo(title, p.Text)
	}
	c.hline(0, 0, c.w(), r, fg)
	x := c.spans(2, 0, c.w()-4, tx(" ", fg), name, tx(" ", fg))
	if n := spansWidth(note); n > 0 && x+n+3 < c.w() {
		c.right(c.w()-1, 0, append(append([]span{tx(" ", fg)}, note...), tx(" ", fg))...)
	}
	return c.sub(0, 1, c.w(), c.h()-1)
}

// keyBar is this set's footer: key caps on a tinted strip.
func keyBar(c canvas, hs []proto.Hint, p render.Palette) {
	y := c.h() - 1
	c.wash(0, y, c.w(), 1, p.Surface)
	x := 1
	for _, h := range hs {
		w := width(h.Key) + width(h.Label) + 4
		if x+w > c.w() {
			return
		}
		key, fg := h.Key, p.Cyan
		if !c.isOn() {
			fg = p.Muted
		}
		x = c.bold(x, y, key, fg)
		x = c.text(x+1, y, h.Label, p.TextDim) + 3
	}
}

// plot rasterises series into braille cells: two by four dots each.
type plot struct {
	w, h int // in cells
	dots []uint8
	ink  []vt.Color
}

func newPlot(w, h int) *plot {
	w, h = max(w, 1), max(h, 1)
	return &plot{w: w, h: h, dots: make([]uint8, w*h), ink: make([]vt.Color, w*h)}
}

func (g *plot) dot(x, y int, fg vt.Color) {
	if x < 0 || y < 0 || x >= g.w*2 || y >= g.h*4 {
		return
	}
	i := y/4*g.w + x/2
	g.dots[i] |= [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}[y%4][x%2]
	g.ink[i] = fg
}

// line joins values from left to right; NaN leaves a gap, because no data is not zero.
func (g *plot) line(values []float64, top float64, fg vt.Color, fill bool) {
	last := -1
	bottom := g.h*4 - 1
	n := g.w * 2
	for x := range n {
		at := x * len(values) / n
		v := math.NaN()
		if len(values) > 0 {
			v = values[at]
		}
		if math.IsNaN(v) {
			last = -1
			continue
		}
		y := bottom - int(min(max(v/top, 0), 1)*float64(bottom)+0.5)
		from, to := y, y
		if last >= 0 {
			from, to = min(last, y), max(last, y)
		}
		if fill {
			to = bottom
		}
		for i := from; i <= to; i++ {
			g.dot(x, i, fg)
		}
		last = y
	}
}

func (g *plot) draw(c canvas) {
	for i, d := range g.dots {
		if d != 0 {
			c.cell(i%g.w, i/g.w, rune(0x2800+int(d)), g.ink[i], 0)
		}
	}
}

// axis draws the scale of a chart and returns the plotting region.
func axis(c canvas, top float64, unit func(float64) string, p render.Palette) canvas {
	w := max(width(unit(top)), width(unit(top/2))) + 1
	for _, at := range []float64{1, 0.5, 0} {
		y := int((1 - at) * float64(c.h()-1))
		c.right(w-1, y, tx(unit(top*at), p.Muted))
		c.hline(w, y, c.w()-w, '┄', mix(p.Border, p.Bg, 20))
	}
	return c.sub(w, 0, c.w()-w, c.h())
}

// signal is a repeatable, uneven measurement for fake live data.
func signal(seed, t int, base, swing float64) float64 {
	s, x := float64(seed), float64(t)
	v := math.Sin(x/(3.1+s*0.4)+s) + 0.6*math.Sin(x/(1.3+s*0.2)+s*2) + 0.4*math.Sin(x*2.7+s)
	return max(base+swing*v/2, 0)
}

func ago(secs int) string {
	if secs < 60 {
		return fmt.Sprintf("%ds ago", secs)
	}
	return fmt.Sprintf("%dm ago", secs/60)
}

// opMark is the symbol and colour of an operation state; the word always follows it.
func opMark(state string, frame int, p render.Palette) (string, vt.Color) {
	switch state {
	case "done", "live", "stopped", "passed":
		return "✓", p.Emerald
	case "failed":
		return "✗", p.Rose
	case "unknown", "no data":
		return "?", p.Amber
	case "sending", "stopping", "waiting", "running":
		return spinner(frame), p.Cyan
	case "kept":
		return "○", p.Muted
	}
	return "·", p.Muted
}
