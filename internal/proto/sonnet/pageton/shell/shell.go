// Package shell is the frame every screen of sonnet's pageton set shares: the
// breadcrumb, the status bar with its three fixed zones, and the "?" sheet that
// lists every key, so a narrow window never hides one.
package shell

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

const (
	minWidth  = 46
	minHeight = 14
)

// Screen is what one component of the set implements.
type Screen interface {
	// Crumbs is the path to what is on screen, outermost first.
	Crumbs() []string
	// State is the left zone of the status bar: a symbol, a word and its colour.
	State(p kit.Pen) (string, vt.Color)
	// Context is the middle zone: position, filters, sort, counts.
	Context() string
	// Keys lists what works right now, most useful first.
	Keys() []proto.Hint
	// Typing means letters are text, so "?" is a letter too.
	Typing() bool
	Handle(k keymap.Key) bool
	Tick(now time.Time) bool
	Body(p kit.Pen)
}

type frame struct {
	screen Screen
	toast  *kit.Toast
	help   bool
}

// New frames s. The screen writes its passing messages to toast.
func New(kind proto.Kind, title, blurb string, toast *kit.Toast, s Screen) proto.Component {
	return kit.New(kind, title, blurb, minWidth, minHeight, &frame{screen: s, toast: toast})
}

func (f *frame) Hints() []proto.Hint {
	if f.help {
		return kit.Hints("esc/?", "close")
	}
	keys := slices.Clone(f.screen.Keys())
	if f.screen.Typing() {
		return keys
	}
	return append(keys, proto.Hint{Key: "?", Label: "keys"})
}

func (f *frame) Handle(k keymap.Key) bool {
	switch {
	case f.help:
		// The sheet is modal: nothing under it moves.
		if k.Name == "esc" || k.Name == "?" {
			f.help = false
		}
		return true
	case k.Name == "?" && !f.screen.Typing():
		f.help = true
		return true
	}
	return f.screen.Handle(k)
}

func (f *frame) Tick(now time.Time) bool {
	faded := f.toast.Tick(now)
	return f.screen.Tick(now) || faded
}

func (f *frame) Draw(p kit.Pen) {
	c := p.Pal()
	crumbs := f.screen.Crumbs()
	x := 1
	for i, crumb := range crumbs {
		if i == len(crumbs)-1 {
			p.Bold(x, 0, crumb, c.Text)
			break
		}
		x = p.Put(x, 0, crumb, c.TextDim)
		x = p.Put(x, 0, " › ", c.Muted)
	}

	// The body first: the status bar reports the page size it found.
	f.screen.Body(p.Sub(1, 2, p.W()-2, p.H()-3))

	bar := p.Block(0, p.H()-1, p.W(), 1, c.SurfaceHi)
	word, fg := f.screen.State(bar)
	bar.Bold(1, 0, word, fg)
	at := max(kit.Width(word)+3, 15)
	room := p.W() - at - 1
	if f.toast.Shown() {
		// A message takes the middle zone and leaves the state where it is.
		f.toast.Draw(bar, at, 0, room)
	} else {
		bar.Cell(at, 0, room, f.screen.Context(), c.TextDim)
	}
	if f.help {
		f.sheet(p)
	}
}

func (f *frame) sheet(p kit.Pen) {
	keys := f.screen.Keys()
	in := p.Modal(min(p.W()-4, 44), len(keys)+4, "Keys on this screen")
	for i, h := range keys {
		in.Bold(1, i+1, kit.Pad(h.Key, 12), p.Pal().Text)
		in.Put(14, i+1, h.Label, p.Pal().TextDim)
	}
}

// Confirm draws a dialog that names its target in lines and says how to answer.
func Confirm(p kit.Pen, title string, lines []string, answer string) {
	w := kit.Width(title) + 6
	for _, l := range append([]string{answer}, lines...) {
		w = max(w, kit.Width(l)+6)
	}
	in := p.Modal(min(w, p.W()-2), len(lines)+5, title)
	for i, l := range lines {
		fg := p.Pal().Text
		if strings.HasPrefix(l, "! ") {
			fg = p.Pal().Amber
		}
		in.Put(1, i, l, fg)
	}
	in.Bold(1, len(lines)+1, answer, p.Pal().Text)
}

// Empty is a designed empty state: what would be here, and what to do next.
func Empty(p kit.Pen, title, next string) {
	y := max(p.H()/3, 0)
	p.Bold(max((p.W()-kit.Width(title))/2, 0), y, title, p.Pal().Text)
	p.Put(max((p.W()-kit.Width(next))/2, 0), y+2, next, p.Pal().TextDim)
}
