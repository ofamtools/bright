package presenter

import (
	"slices"

	"bright/internal/tui/value"
)

// TallRows makes a collection scroll by lines and not by rows, for rows that may be higher than the view.
// Above, Below, Active and Caret name properties.
type TallRows struct {
	On           bool
	Above, Below string // empty lines that a row wants around it; between two rows the larger wish counts
	Active       string // the lines of a row while it is active: the cursor is on it and the keys go there
	Caret        string // the line of the row with the cursor that has to be in sight, while it is edited
	Away         bool   // the keys go elsewhere, so that no row is active
	Pins         int    // so many of the rows that hold the one with the cursor stay in sight above it
}

// PinnedPresenter is the second face of a collection of tall rows: the rows that lie over its first lines,
// and their numbers.
type PinnedPresenter interface {
	Pinned(height int) ([]int, []ItemPresenter)
}

// span is where a row stands among all lines: its first one, and the one behind its last.
type span struct{ from, to int }

func (c collection) wish(n int, property string) int {
	if property == "" {
		return 0
	}
	lines, _ := c.data.Value(c.visible[n], property).Int()
	return max(0, int(lines))
}

// space is how many empty lines are above a row.
func (c collection) space(n int) int {
	if n == 0 || !c.shape.Tall.On {
		return 0
	}
	return max(c.wish(n, c.shape.Tall.Above), c.wish(n-1, c.shape.Tall.Below))
}

func (c collection) active(n int) bool { return n == c.at && !c.shape.Tall.Away }

func (c collection) lines(n int) int {
	if c.shape.Tall.Active != "" && c.active(n) {
		return max(1, c.wish(n, c.shape.Tall.Active))
	}
	return max(1, c.wish(n, c.shape.Lines))
}

// spans places every row that shows, and says how many lines they have together.
func (c collection) spans() ([]span, int) {
	out, y := make([]span, len(c.visible)), 0
	for n := range out {
		y += c.space(n)
		out[n] = span{y, y + c.lines(n)}
		y = out[n].to
	}
	return out, y
}

// scrolled is the first line in view. A new row under the cursor comes into sight with the margin around it
// and below the rows that are pinned; a jump inside the view moves nothing. While the cursor stays on its
// row, a part of that row stays in sight, and the line with the caret always does.
func (c collection) scrolled(rows []span, total, height int) int {
	at, top, most := rows[c.at], c.state.TopLine, max(0, total-height)
	far := c.at - c.state.SettledAt
	switch settled := c.state.Settled; {
	case c.shape.Tall.Caret != "" && c.data.Value(c.visible[c.at], c.shape.Tall.Caret).Kind() == value.Int:
		line := at.from + min(c.wish(c.at, c.shape.Tall.Caret), at.to-at.from-1)
		top = max(min(top, line), line-height+1)
	case settled != "" && settled == id(c.data.Ref(c.visible[c.at])):
		if at.to <= top {
			top = at.from
		} else if at.from >= top+height {
			top = at.from - height + 1
		}
	case settled != "" && (far > 1 || far < -1) && at.from >= top && at.to <= top+height:
	default:
		pad := 0
		if height > 2 {
			pad = max(0, min(c.shape.Scrolloff, (height-1)/2))
		}
		if at.from < top+pad {
			top = at.from - pad
		} else if at.from >= top+height-pad {
			top = at.from - height + 1 + pad
		}
		top = max(0, min(top, most))
		if over := len(c.pins(rows, top, height, height)); at.from < top+over {
			top = at.from - over
		}
	}
	return max(0, min(top, most))
}

// pins are the rows that hold the one with the cursor and that began above the view, the outermost first.
// They never take the last two lines, nor more than room.
func (c collection) pins(rows []span, top, height, room int) []int {
	limit := min(c.shape.Tall.Pins, height-2, room)
	if top <= 0 || limit <= 0 {
		return nil
	}
	var above, out []int
	for p, ok := c.parent(c.visible[c.at]); ok; p, ok = c.parent(p) {
		if n, ok := slices.BinarySearch(c.visible, p); ok {
			above = append(above, n)
		}
	}
	for _, n := range slices.Backward(above) {
		if rows[n].from < top+min(len(out), limit) {
			out = append(out, n)
		}
	}
	return out[max(0, len(out)-limit):]
}

func (c collection) Pinned(height int) ([]int, []ItemPresenter) {
	if !c.shape.Tall.On || len(c.visible) == 0 || height <= 0 {
		return nil, nil
	}
	rows, total := c.spans()
	top := c.scrolled(rows, total, height)
	at := c.pins(rows, top, height, rows[c.at].from-top)
	out := make([]ItemPresenter, len(at))
	for i, n := range at {
		out[i] = c.wrap(n, -1, false)
	}
	return at, out
}

// tallWindow has every row of which a line shows below the pins, and the next one when only the space above
// it does. Top is how much of the first one is out of sight, with the space above it.
func (c *collection) tallWindow(height int) (value.ScrollWindow, []ItemPresenter) {
	rows, total := c.spans()
	top := c.scrolled(rows, total, height)
	from := top + len(c.pins(rows, top, height, rows[c.at].from-top))
	first, _ := slices.BinarySearchFunc(rows, from, func(r span, line int) int { return r.to - line - 1 })
	win := value.ScrollWindow{First: first, Total: len(rows), Before: first, Top: from}
	if first > 0 {
		win.Top -= rows[first-1].to
	}
	var out []ItemPresenter
	n := first
	for ; n < len(rows) && rows[n].from < top+height; n++ {
		out = append(out, c.wrap(n, first, false))
	}
	win.After = len(rows) - n
	if n < len(rows) && n > 0 && rows[n-1].to < top+height {
		out = append(out, c.wrap(n, first, true))
	}
	return win, out
}

// settle remembers what a view of this height shows.
func (c *collection) settle(height int) {
	rows, total := c.spans()
	c.state.TopLine = c.scrolled(rows, total, height)
	c.state.Settled, c.state.SettledAt = id(c.data.Ref(c.visible[c.at])), c.at
	win, _ := c.tallWindow(height)
	c.state.Top = win.First
}

// nudge scrolls one line instead of leaving a row that goes on out of sight, and says whether it did.
func (c *collection) nudge(by, height int) bool {
	if !c.shape.Tall.On || height <= 0 || len(c.visible) == 0 {
		return false
	}
	rows, total := c.spans()
	at, top, by := rows[c.at], c.state.TopLine, c.clamp(c.at+by)-c.at
	switch {
	case (by == 1 || by == 0 && c.at == len(rows)-1) && at.to > top+height && top < total-height:
		c.state.TopLine++
	case (by == -1 || by == 0 && c.at == 0) && at.from < top && top > 0:
		c.state.TopLine--
	default:
		return false
	}
	c.state.Settled, c.state.SettledAt = id(c.data.Ref(c.visible[c.at])), c.at
	return true
}
