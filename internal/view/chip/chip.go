// Package chip renders declarative badge and interactive button chips for views,
// including exclusive pal.Focus focus chrome and clickable HitZone registration.
package chip

import (
	"ofam.dev/mabuchii/internal/render"
	"github.com/mattn/go-runewidth"
	"ofam.dev/o-term/vt"
)

// Item is one interactive action badge or button collected from a bound view.
type Item struct {
	Label  string
	Action string
	Args   map[string]any
	Head   bool
	Row    int
}

// Ref links a rendered cell back to its collected Item index (-1 when non-interactive).
type Ref struct {
	Action string
	Index  int
}

// Focus tells Draw whether the action bar is live-focused and which chip index has focus.
type Focus struct {
	Active bool
	Index  int
}

// Style describes how to draw one badge or interactive button chip.
type Style struct {
	Label   string
	Button  bool
	Bold    bool
	Max     int
	FG      vt.Color
	Ref     Ref
	Focused bool
}

// Collector accumulates interactive chips while a view is being bound.
type Collector struct {
	items  []Item
	inHead bool
	row    int
}

// SetRow records whether subsequent chips belong to the head (sec < 0) or body row.
func (c *Collector) SetRow(sec, row int) { c.inHead, c.row = sec < 0, row }

// Items returns the collected interactive chips.
func (c *Collector) Items() []Item { return c.items }

// Add appends an interactive chip item when show is a badge/button with an action ID.
func (c *Collector) Add(show, label, actionID string, args map[string]any) Ref {
	if (show != "badge" && show != "button") || actionID == "" {
		return Ref{Index: -1}
	}
	idx := len(c.items)
	c.items = append(c.items, Item{Label: label, Action: actionID, Args: args, Head: c.inHead, Row: c.row})
	return Ref{Action: actionID, Index: idx}
}

// Flag converts a boolean setting into a view path value ("true" or "").
func Flag(on bool) string {
	if on {
		return "true"
	}
	return ""
}

// BarFocus paints the left focus accent when the row holds the focused action chip,
// returning the active chip index (or -1) and row background color.
func BarFocus(scr *render.Screen, x, y, right int, pal render.Palette, bg vt.Color, f Focus, rowHas bool) (int, vt.Color) {
	if !f.Active || !rowHas {
		return -1, bg
	}
	scr.FillRect(render.Rect{X: x - 1, Y: y, W: right - x + 1, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
	scr.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
	return f.Index, pal.FocusBg
}

// Draw paints a badge or interactive button chip at (x, y) and registers a clickable
// page HitZone when Ref.Action is non-empty. Focused interactive chips use pal.Focus
// exclusively for focus chrome; unfocused buttons use semantic FG on pal.Surface.
func Draw(scr *render.Screen, x, y, right int, pal render.Palette, st Style) int {
	label := st.Label
	if st.Max > 0 {
		label = runewidth.Truncate(label, st.Max, "…")
	}
	fg, bg, bold := pal.Bg, st.FG, st.Bold
	if st.Button {
		fg, bg = st.FG, pal.Surface
	}
	if st.Focused && st.Ref.Action != "" {
		fg, bg, bold = pal.Bg, pal.Focus, true
	}
	endX := scr.DrawBadge(x, y, right, label, fg, bg, bold)
	if endX > x && st.Ref.Action != "" && st.Ref.Index >= 0 {
		scr.AddHit(render.HitZone{
			Rect:  render.Rect{X: x, Y: y, W: endX - x, H: 1},
			Scope: "page",
			Kind:  "action",
			ID:    st.Ref.Action,
			Index: st.Ref.Index,
		})
	}
	return endX
}

// HeadCount returns the number of interactive action chips in the head.
func HeadCount(items []Item) int {
	n := 0
	for _, it := range items {
		if it.Head {
			n++
		}
	}
	return n
}

// Lookup returns the declarative action, arguments, and row index (-1 for head) for chip i.
func Lookup(items []Item, i int) (string, map[string]any, int, bool) {
	if i < 0 || i >= len(items) {
		return "", nil, -1, false
	}
	it := items[i]
	if it.Head {
		return it.Action, it.Args, -1, true
	}
	return it.Action, it.Args, it.Row, true
}
