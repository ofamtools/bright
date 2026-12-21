package opus

import (
	"strings"
	"time"

	"bright/internal/keymap"
	"bright/internal/proto"
	"bright/internal/render"
)

// body is what a template implements; component adds the descriptive half.
type body interface {
	hints() []proto.Hint
	handle(k keymap.Key) bool
	draw(c canvas, p render.Palette)
}

// ticker is implemented by bodies that animate or receive fake live data.
type ticker interface {
	tick(now time.Time) bool
}

type component struct {
	title string
	blurb string
	kind  proto.Kind
	body  body
}

func newComponent(kind proto.Kind, title, blurb string, b body) proto.Component {
	return &component{title: title, blurb: blurb, kind: kind, body: b}
}

func (c *component) Title() string            { return c.title }
func (c *component) Blurb() string            { return c.blurb }
func (c *component) Kind() proto.Kind         { return c.kind }
func (c *component) Hints() []proto.Hint      { return c.body.hints() }
func (c *component) Handle(k keymap.Key) bool { return c.body.handle(k) }

func (c *component) Tick(now time.Time) bool {
	if t, ok := c.body.(ticker); ok {
		return t.tick(now)
	}
	return false
}

func (c *component) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if !live {
		// Without the keyboard nothing may wear the focus colours.
		pal.Focus, pal.BorderFocus, pal.FocusBg = pal.TextDim, pal.Border, pal.SurfaceHi
	}
	cv := newCanvas(s, r, live)
	cv.fill(pal.Bg)
	c.body.draw(cv, pal)
}

func newSet(skill, title, thesis string, build ...func() proto.Component) proto.Set {
	set := proto.Set{ModelID: "opus", ModelLabel: "Opus 5.5", SkillID: skill, Title: title, Thesis: thesis, New: build}
	for _, s := range proto.Skills() {
		if s.ID == skill {
			set.SkillLabel = s.Label
		}
	}
	return set
}

// keys builds hints from key, label pairs.
func keys(pairs ...string) []proto.Hint {
	var out []proto.Hint
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, proto.Hint{Key: pairs[i], Label: pairs[i+1]})
	}
	return out
}

// hintLine renders hints as spans for sets that show their own key bar.
func hintLine(hs []proto.Hint, p render.Palette) []span {
	var out []span
	for i, h := range hs {
		if i > 0 {
			out = append(out, tx("   ", p.Muted))
		}
		key := strings.NewReplacer("up/down", "↑↓", "left/right", "←→", "enter", "⏎").Replace(h.Key)
		out = append(out, bo(key, p.TextDim), tx(" "+h.Label, p.Muted))
	}
	return out
}
