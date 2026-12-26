package render

import (
	"cmp"
	"math"
	"slices"

	"bright/internal/vt"
)

// edgeSteps is how many colours a gradient has. That many still look smooth, and neighbours
// that share one need no new colour code.
const edgeSteps = 24

// Edge colours the lines of a box: from one colour at the top left to another at the bottom
// right, on both ways around. The zero Edge changes nothing.
type Edge struct {
	from, to vt.Color
	turn     float64
	shown    bool
}

// NewEdge makes the colours readable on bg. turn moves them along the border: 1 is once around.
func NewEdge(from, to, bg vt.Color, turn float64) Edge {
	return Edge{from: Readable(from, bg), to: Readable(to, bg), turn: turn, shown: true}
}

func (e Edge) Shown() bool { return e.shown }

// at is the colour at a place along the border, from 0 at the top left to 1 there again.
func (e Edge) at(place float64) vt.Color {
	place -= e.turn
	place -= math.Floor(place)
	step := int(math.Round((1 - math.Abs(2*place-1)) * edgeSteps))
	return BlendColor(e.from, e.to, step*100/edgeSteps, e.from)
}

// DrawEdge gives the border cells of r the colours of e. Their signs and background stay.
func (s *Screen) DrawEdge(r Rect, e Edge) {
	if !e.Shown() || r.W < 2 || r.H < 2 {
		return
	}
	// A cell is about twice as high as it is wide.
	w, h := float64(r.W-1), 2*float64(r.H-1)
	around := 2 * (w + h)
	paint := func(x, y int, way float64) {
		c := s.CellAt(x, y)
		c.FG = e.at(way / around)
		s.SetCell(x, y, c)
	}
	for i := range r.W {
		paint(r.X+i, r.Y, float64(i))
		paint(r.X+i, r.Y+r.H-1, w+h+w-float64(i))
	}
	for i := 1; i < r.H-1; i++ {
		paint(r.X+r.W-1, r.Y+i, w+2*float64(i))
		paint(r.X, r.Y+i, around-2*float64(i))
	}
}

// FillEdge runs the colours of e once over the row r, behind its text. Each letter gets the
// one of the inks that is easiest to read there. Without inks the letters get the colours.
func (s *Screen) FillEdge(r Rect, e Edge, inks ...vt.Color) {
	for i := range r.W {
		c, color := s.CellAt(r.X+i, r.Y), e.at(float64(i)/float64(r.W))
		if len(inks) == 0 {
			c.FG = color
		} else {
			c.BG = color
			c.FG = slices.MaxFunc(inks, func(a, b vt.Color) int { return cmp.Compare(contrast(a, color), contrast(b, color)) })
		}
		s.SetCell(r.X+i, r.Y, c)
	}
}

// Readable moves a colour towards black or white until it stands out from bg.
func Readable(c, bg vt.Color) vt.Color {
	if !c.IsRGB() || !bg.IsRGB() {
		return c
	}
	towards := vt.RGB(255, 255, 255)
	if light(bg) > 0.18 {
		towards = vt.RGB(0, 0, 0)
	}
	out := c
	for pct := 10; pct <= 100 && contrast(out, bg) < 3; pct += 10 {
		out = BlendColor(c, towards, pct, c)
	}
	return out
}

func contrast(a, b vt.Color) float64 {
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// light is how bright a colour looks, from 0 to 1.
func light(c vt.Color) float64 {
	part := func(v uint8) float64 { return math.Pow(float64(v)/255, 2.2) }
	r, g, b := c.Components()
	return 0.2126*part(r) + 0.7152*part(g) + 0.0722*part(b)
}
