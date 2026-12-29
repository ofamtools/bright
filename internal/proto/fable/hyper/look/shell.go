package look

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

// Screen is a view that also says when it is taking text. While it does, every
// printable key belongs to the text and the help key is not offered.
type Screen interface {
	kit.View
	Typing() bool
}

type shell struct {
	screen     Screen
	blurb      string
	minW, minH int
	help       bool
}

// New wraps a screen with the help sheet on ? and a too-small state that says
// what is needed. The hint bar of the kit stays below it.
func New(kind proto.Kind, title, blurb string, minW, minH int, s Screen) proto.Component {
	return kit.New(kind, title, blurb, 1, 2, &shell{screen: s, blurb: blurb, minW: minW, minH: minH})
}

func (s *shell) Hints() []proto.Hint {
	if s.help {
		return kit.Hints("esc", "close the keys")
	}
	h := s.screen.Hints()
	if !s.screen.Typing() {
		h = append(h, proto.Hint{Key: "?", Label: "keys"})
	}
	return h
}

func (s *shell) Handle(k keymap.Key) bool {
	if s.help {
		s.help = false
		return true
	}
	if s.screen.Handle(k) {
		return true
	}
	if k.Name == "?" && !s.screen.Typing() {
		s.help = true
		return true
	}
	return false
}

func (s *shell) Tick(now time.Time) bool { return s.screen.Tick(now) }

func (s *shell) Draw(p kit.Pen) {
	if p.W() < s.minW || p.H() < s.minH {
		c := Of(p)
		p.Bold(0, 0, "! too small", c.Warn)
		p.Put(0, 1, "need "+strconv.Itoa(s.minW)+"x"+strconv.Itoa(s.minH+1), c.Text)
		p.Put(0, 2, "have "+strconv.Itoa(p.W())+"x"+strconv.Itoa(p.H()+1), c.Muted)
		p.Put(0, 3, "nothing is lost", c.Muted)
		p.Put(0, 4, "keys still work", c.Muted)
		return
	}
	s.screen.Draw(p)
	if s.help {
		s.sheet(p)
	}
}

// sheet lists every key that works now, also those the hint bar had no room for.
func (s *shell) sheet(p kit.Pen) {
	hs := s.screen.Hints()
	keyW := 4
	for _, h := range hs {
		keyW = max(keyW, kit.Width(h.Key))
	}
	c := Of(p)
	m := p.Modal(min(p.W(), 52), min(p.H(), len(hs)+6), "Keys that work now")
	y := 0
	for _, l := range Wrap(s.blurb, m.W()) {
		m.Put(0, y, l, c.Muted)
		y++
	}
	y++
	for _, h := range hs {
		m.Bold(0, y, h.Key, c.Text)
		m.Put(keyW+2, y, h.Label, c.Muted)
		y++
	}
}
