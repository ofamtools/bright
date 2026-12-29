package ui

import (
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

// Group is one category of keys on the keys overlay.
type Group struct {
	Name string
	Keys []proto.Hint
}

// Help is the keys overlay that "?" opens on every screen. While open it has
// the whole keyboard: any key closes it and nothing reaches the view.
type Help struct{ open bool }

func (h *Help) Open() bool { return h.open }
func (h *Help) Show()      { h.open = true }

// Key opens on "?" and closes on any key. It reports whether k was consumed.
func (h *Help) Key(k keymap.Key) bool {
	if h.open {
		h.open = false
		return true
	}
	if k.Name == "?" {
		h.open = true
		return true
	}
	return false
}

// Hints are the hints of the open overlay.
func (h *Help) Hints() []proto.Hint { return kit.Hints("esc", "close keys") }

// Draw shows the groups, the keys of the current view first.
func (h *Help) Draw(p kit.Pen, title string, groups []Group) {
	if !h.open {
		return
	}
	rows, keyW := 0, 0
	for _, g := range groups {
		rows += len(g.Keys) + 2
		for _, k := range g.Keys {
			keyW = max(keyW, kit.Width(k.Key))
		}
	}
	m := p.Modal(min(keyW+36, p.W()-2), rows+3, "Keys · "+title)
	c := p.Pal()
	list := m.Sub(0, 0, m.W(), max(m.H()-1, 0)) // the last row says how to close
	y := 1
	for _, g := range groups {
		list.Put(0, y, g.Name, c.TextDim)
		for i, k := range g.Keys {
			list.Bold(2, y+1+i, k.Key, c.Text)
			list.Put(2+keyW+2, y+1+i, k.Label, c.TextDim)
		}
		y += len(g.Keys) + 2
	}
	m.Put(0, m.H()-1, "any key closes", c.Muted)
}
