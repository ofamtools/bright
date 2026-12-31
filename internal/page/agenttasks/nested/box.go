// Package nested has the two boxes that stand inside an agent task: the prompts that it was found
// in, and what the agent said about it. The page tells a Box what to show and where the cursor is.
package nested

import (
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// ZoneOpen is the hit zone of a link to a turn or a pane. Its ID is kind:id.
const ZoneOpen = "agent_task_open"

// Content makes the lines of a box for a width, and says at which of them each row begins.
type Content func(w int, pal render.Palette) ([]line, []int)

// Box is one scrolling box beside the list: its lines, and at which of them each stop begins.
type Box struct {
	madeFor string
	lines   []line
	starts  []int
	cursor  int
	top     int
	room    int
	seek    bool // the cursor moved, so its stop has to come into sight
}

// At is the row with the cursor.
func (c Box) At() int { return c.cursor }

// Pick moves the cursor to row i of n.
func (c *Box) Pick(i, n int) { c.cursor, c.seek = max(0, min(i, n-1)), true }

// Scroll moves the view without the cursor, as far as there are lines.
func (c *Box) Scroll(by int) { c.top = max(0, min(c.top+by, len(c.lines)-c.room)) }

// lay takes the lines that make gives, unless it has them already for the same key.
func (c *Box) lay(key string, room int, build Content, w int, pal render.Palette) {
	if key != c.madeFor || c.lines == nil {
		c.madeFor = key
		c.lines, c.starts = build(w, pal)
	}
	c.room = room
	if c.seek && c.cursor < len(c.starts) {
		c.top, c.seek = c.starts[c.cursor], false
		end := len(c.lines)
		if c.cursor+1 < len(c.starts) {
			end = c.starts[c.cursor+1]
		}
		// What was meant can stand far down in a long prompt.
		if i := slices.IndexFunc(c.lines[c.top:end], line.marked); i >= room {
			c.top += i - room/2
		}
	}
	c.Scroll(0)
}

// Draw paints the box. The content is made again only when key, the width or the colours are
// others. A click on it, or on one of its rows, comes back as zone.
func (c *Box) Draw(sc *render.Screen, r render.Rect, title, zone string, focused bool, key string, content Content, pal render.Palette) {
	if r.H < 3 || r.W < 12 {
		return
	}
	border := pal.Border
	if focused {
		border = pal.Focus
	}
	sc.DrawCardBoxHitClipped(r, r, border, pal.Surface, "page", zone, "", -1)
	sc.DrawTruncated(r.X+2, r.Y, r.W-4, " "+title+" ", pal.Teal, pal.Surface, vt.AttrBold)
	w := r.W - 4
	c.lay(fmt.Sprint(key, "\n", w, pal), r.H-2, content, w, pal)
	for i, l := range c.lines[c.top:min(len(c.lines), c.top+c.room)] {
		l.draw(sc, r.X+2, r.Y+1+i, w, focused && l.of(c.cursor), zone, pal)
	}
	if len(c.lines) > c.room {
		sc.DrawScrollBadge(r.X+r.W-2, r.Y, c.top, c.room, len(c.lines), pal, pal.Surface)
	}
}
