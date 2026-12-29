package render

import (
	"cmp"
	"math"
	"slices"

	"ofam.dev/o-term/vt"
)

// edgeSteps is how many colours a gradient has. That many still look smooth, and neighbours
// that share one need no new colour code.
const edgeSteps = 24

// Edge is a loop of colours: each goes over into the next, and the last into the first. Around
// a box it starts at the top left. The zero Edge changes nothing.
type Edge struct {
	colors []vt.Color
	turn   float64
	part   float64 // how much of the loop is in sight at a time
	vivid  bool    // what is between two colours is as strong as they are
}

// NewEdge makes the colours readable on bg. turn moves them along the border: 1 is once around.
func NewEdge(from, to, bg vt.Color, turn float64) Edge {
	return Edge{colors: []vt.Color{Readable(from, bg), Readable(to, bg)}, turn: turn, part: 1}
}

// NewLoop goes through all of the colours and shows part of them at a time, 1 for the whole
// loop. turn moves them on: 1 is once through.
func NewLoop(colors []vt.Color, part, turn float64) Edge {
	return Edge{colors: colors, turn: turn, part: part, vivid: true}
}

func (e Edge) Shown() bool { return len(e.colors) > 0 }

// at is the colour at a place along the border, from 0 at the top left to 1 there again.
func (e Edge) at(place float64) vt.Color {
	place = place*e.part - e.turn
	place = (place - math.Floor(place)) * float64(len(e.colors))
	i := int(place) % len(e.colors)
	from, to := e.colors[i], e.colors[(i+1)%len(e.colors)]
	way := place - math.Floor(place)
	if e.vivid {
		return blendVivid(from, to, way)
	}
	return BlendColor(from, to, int(math.Round(way*edgeSteps))*100/edgeSteps, from)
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

// FillEdge runs the colours of e over the row r, behind its text. Each letter gets the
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
