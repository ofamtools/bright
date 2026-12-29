package kit

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// View is what a template implements. Draw gets the rect above the hint bar.
type View interface {
	Hints() []proto.Hint
	Handle(k keymap.Key) bool
	Tick(now time.Time) bool
	Draw(p Pen)
}

type component struct {
	view         View
	kind         proto.Kind
	title, blurb string
	minW, minH   int
}

// New adapts a view to proto.Component. It owns the two things every template
// shares: the truthful too-small state and the hint bar, made from View.Hints.
func New(kind proto.Kind, title, blurb string, minW, minH int, v View) proto.Component {
	return &component{view: v, kind: kind, title: title, blurb: blurb, minW: minW, minH: minH}
}

func (c *component) Title() string    { return c.title }
func (c *component) Blurb() string    { return c.blurb }
func (c *component) Kind() proto.Kind { return c.kind }

func (c *component) Hints() []proto.Hint      { return c.view.Hints() }
func (c *component) Handle(k keymap.Key) bool { return c.view.Handle(k) }
func (c *component) Tick(now time.Time) bool  { return c.view.Tick(now) }

func (c *component) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	p := Pen{s: s, r: r, pal: pal, live: live, bg: pal.Bg}
	p.fill()
	if r.W < c.minW || r.H < c.minH {
		tooSmall(p, c.minW, c.minH)
		return
	}
	c.view.Draw(p.Sub(0, 0, r.W, r.H-1))
	footer(p.Sub(0, r.H-1, r.W, 1), c.Hints())
}

func tooSmall(p Pen, w, h int) {
	p.Bold(0, 0, "! too small", p.Pal().Amber)
	p.Put(0, 1, "need "+strconv.Itoa(w)+"x"+strconv.Itoa(h), p.Pal().Text)
	p.Put(0, 2, "have "+strconv.Itoa(p.W())+"x"+strconv.Itoa(p.H()), p.Pal().TextDim)
	p.Put(0, 3, "resize the window", p.Pal().TextDim)
}

// footer lays hints out as "key action ⋅ key action", dropping from the right
// until the line fits and always keeping "?" last.
func footer(p Pen, hs []proto.Hint) {
	var help *proto.Hint
	if n := len(hs); n > 0 && hs[n-1].Key == "?" {
		help, hs = &hs[n-1], hs[:n-1]
	}
	room := p.W() - 1
	if help != nil {
		room -= Width(help.Label) + 5
	}
	x := 1
	draw := func(h proto.Hint) {
		if x > 1 {
			x = p.Put(x, 0, " ⋅ ", p.Pal().Border)
		}
		x = p.Attr(x, 0, h.Key, p.Pal().Text, vt.AttrBold)
		x = p.Put(x, 0, " "+h.Label, p.Pal().TextDim)
	}
	for _, h := range hs {
		need := Width(h.Key) + 1 + Width(h.Label)
		if x > 1 {
			need += 3
		}
		if x+need > room {
			break
		}
		draw(h)
	}
	if help != nil {
		draw(*help)
	}
}

// Hints builds hints from key, label pairs.
func Hints(kv ...string) []proto.Hint {
	out := make([]proto.Hint, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, proto.Hint{Key: kv[i], Label: kv[i+1]})
	}
	return out
}
