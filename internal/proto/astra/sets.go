// Package astra holds the Astra 6.3 prototype sets.
package astra

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"github.com/mattn/go-runewidth"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type build = func() proto.Component
type ink = vt.Color
type palette = render.Palette
type buffer = textedit.Buffer

func Sets() []proto.Set {
	return []proto.Set{agentSet(), gfargoSet(), hyperSet(), folioSet(), ofamSet()}
}

func set(id, title, thesis string, constructors ...build) proto.Set {
	for _, s := range proto.Skills() {
		if s.ID == id {
			return proto.Set{ModelID: "astra", ModelLabel: "Astra 6.3", SkillID: id, SkillLabel: s.Label, Title: title, Thesis: thesis, New: constructors}
		}
	}
	panic(id)
}

type view struct {
	kind         proto.Kind
	title, blurb string
	paint        func(canvas, palette, int, int)
	keys         func() bindings
	tick         func() bool
}

func (v view) Title() string       { return v.title }
func (v view) Blurb() string       { return v.blurb }
func (v view) Kind() proto.Kind    { return v.kind }
func (v view) Tick(time.Time) bool { return v.tick != nil && v.tick() }
func (v view) Hints() []proto.Hint { return v.keys().labels() }
func (v view) Handle(k keymap.Key) bool {
	if k.Name == "ctrl+g" {
		return false
	}
	return v.keys().dispatch(k)
}
func (v view) Draw(s *render.Screen, r render.Rect, p palette, live bool) {
	s.FillRect(r, ' ', p.Text, p.Bg, 0)
	if !live {
		p.Focus, p.FocusBg = p.TextDim, p.SurfaceHi
	}
	v.paint(canvas{s, r, live, p.Bg, p.Focus, p.FocusBg}, p, r.W, r.H)
}

type bindings struct {
	hints   []proto.Hint
	actions map[string]func()
	edit    func(keymap.Key) bool
}

func (b *bindings) add(keys, label string, f func()) {
	if b.actions == nil {
		b.actions = map[string]func(){}
	}
	b.hints = append(b.hints, proto.Hint{Key: keys, Label: label})
	names := strings.Split(keys, "/")
	if keys == "/" {
		names = []string{keys}
	}
	for _, n := range names {
		b.actions[n] = f
	}
}
func (b *bindings) input(buf *buffer, label string, changed func()) {
	b.hints = append(b.hints, proto.Hint{Key: "type", Label: label})
	b.edit = func(k keymap.Key) bool {
		if !buf.HandleReadline(k) {
			return false
		}
		if changed != nil {
			changed()
		}
		return true
	}
}
func (b bindings) dispatch(k keymap.Key) bool {
	if f := b.actions[k.Name]; f != nil {
		f()
		return true
	}
	return k.Name != "esc" && b.edit != nil && b.edit(k)
}
func (b *bindings) move(pos *int, n int) {
	if n < 2 {
		return
	}
	b.add("up", "prev", func() { *pos = (*pos + n - 1) % n })
	b.add("down", "next", func() { *pos = (*pos + 1) % n })
}

type canvas struct {
	s                    *render.Screen
	r                    render.Rect
	live                 bool
	bg, focus, highlight ink
}

func (c canvas) strip(x, y, w int, bg ink) canvas {
	w = min(w, c.r.W-x)
	if x >= 0 && w > 0 && y >= 0 && y < c.r.H {
		c.s.FillRect(render.Rect{X: c.r.X + x, Y: c.r.Y + y, W: w, H: 1}, ' ', bg, bg, 0)
	}
	c.bg = bg
	return c
}
func (c canvas) cell(x, y, w int, fg ink, t string, attr vt.Attr) {
	if x < 0 || y < 0 || y >= c.r.H {
		return
	}
	c.s.DrawTruncated(c.r.X+x, c.r.Y+y, min(w, c.r.W-x), t, fg, c.bg, attr)
}
func (c canvas) col(x, y, w int, fg ink, t string) { c.cell(x, y, w, fg, t, 0) }
func (c canvas) line(x, y int, fg ink, t string)   { c.col(x, y, c.r.W-x-1, fg, t) }
func (c canvas) title(x, y int, fg ink, t string)  { c.cell(x, y, c.r.W-x-1, fg, t, vt.AttrBold) }
func (c canvas) pick(x, y, w int, active bool) canvas {
	if active {
		c = c.strip(x, y, w, c.highlight)
		c.title(x, y, c.focus, "›")
	}
	return c
}
func (c canvas) input(x, y, w int, fg ink, b *buffer, active bool) {
	w = min(w, c.r.W-x)
	if w < 2 || x < 0 || y < 0 || y >= c.r.H {
		return
	}
	t := []rune(b.String())
	i := b.Cursor()
	start := i
	offset := 0
	for start > 0 && offset+runewidth.RuneWidth(t[start-1]) < w-1 {
		start--
		offset += runewidth.RuneWidth(t[start])
	}
	c.col(x, y, w, fg, string(t[start:]))
	if c.live && active {
		c.s.SetCursor(c.r.X+x+offset, c.r.Y+y, true)
	}
}
func matches(q string, names []string) []int {
	var out []int
	for i, n := range names {
		if strings.Contains(strings.ToLower(n), strings.ToLower(q)) {
			out = append(out, i)
		}
	}
	return out
}
func choose[T any](ok bool, a, b T) T {
	if ok {
		return a
	}
	return b
}
func toggle(v *bool) func()             { return func() { *v = !*v } }
func cycle(i *int, n int) func()        { return func() { *i = (*i + 1) % n } }
func (b bindings) labels() []proto.Hint { return b.hints }

func fuzzy(q string, labels []string) []int {
	var out []int
	for i, t := range labels {
		rest := strings.ToLower(t)
		ok := true
		for _, ch := range strings.ToLower(q) {
			_, rest, ok = strings.Cut(rest, string(ch))
			if !ok {
				break
			}
		}
		if ok {
			out = append(out, i)
		}
	}
	return out
}
