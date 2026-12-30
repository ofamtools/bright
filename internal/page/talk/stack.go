package talk

import (
	"slices"

	pagelist "ofam.dev/mabuchii/internal/page/list"
)

// Stack is where the owner reads in exchanges that stand below each other, the newest on top.
// It lays out only those on screen, so a long conversation costs no more than a short one.
type Stack struct {
	turnID    string // the exchange at the top; empty follows the newest
	down      int    // lines of it above the screen
	rows      int
	scrolloff int
	pastEnd   bool
	seek      bool // go down to the first marked line
	placed    bool // an exchange was put at the top, also when little of the list follows it
}

// SetScroll configures the scrolloff margin and scroll-past-end behavior.
func (st *Stack) SetScroll(scrolloff int, pastEnd bool) {
	st.scrolloff = max(0, scrolloff)
	st.pastEnd = pastEnd
}

// Placed is a line on screen, and the place in the list of the exchange it belongs to.
type Placed struct {
	line Line
	at   int
}

func (p Placed) Line() Line { return p.line }
func (p Placed) At() int    { return p.at }

// NewStack starts at the newest exchange.
func NewStack() Stack { return Stack{seek: true} }

// At is the place in list of the exchange at the top. The list is the oldest first.
func (st *Stack) At(list []Exchange) int {
	if i := slices.IndexFunc(list, func(ex Exchange) bool { return ex.Turn().ID == st.turnID }); i >= 0 {
		return i
	}
	return len(list) - 1
}

func (st *Stack) Current(list []Exchange) (Exchange, bool) {
	if len(list) == 0 {
		return Exchange{}, false
	}
	return list[st.At(list)], true
}

// Show puts exchange i at the top. The newest one is followed when new ones come.
func (st *Stack) Show(list []Exchange, i int) {
	if len(list) == 0 {
		return
	}
	i = max(0, min(i, len(list)-1))
	st.down, st.seek, st.placed = 0, true, true
	st.keep(list, i)
}

func (st *Stack) keep(list []Exchange, i int) {
	if st.turnID = list[i].Turn().ID; i == len(list)-1 && st.down == 0 {
		st.turnID = ""
	}
}

// Leave goes to a neighbour when the exchange at the top is about to leave the list.
func (st *Stack) Leave(list []Exchange) {
	switch at := st.At(list); {
	case at > 0:
		st.Show(list, at-1)
	case len(list) > 1:
		st.Show(list, 1)
	}
}

// block is one exchange, with the line that parts it from the older one below.
func block(list []Exchange, i int, body func(Exchange) []Line) []Line {
	lines := body(list[i])
	if i > 0 {
		lines = append(slices.Clip(lines), Line{})
	}
	return lines
}

// lines is up to n lines from the top of the screen on.
func (st *Stack) lines(list []Exchange, n int, body func(Exchange) []Line) []Placed {
	var out []Placed
	skip := st.down
	for i := st.At(list); i >= 0 && len(out) < n; i-- {
		for _, line := range block(list, i, body) {
			if skip > 0 {
				skip--
			} else if len(out) < n {
				out = append(out, Placed{line, i})
			}
		}
	}
	return out
}

// Shown is the lines on screen.
func (st *Stack) Shown(list []Exchange, body func(Exchange) []Line) []Placed {
	return st.lines(list, st.rows, body)
}

// HasAbove reports whether there are conversation lines scrolled above the current window.
func (st *Stack) HasAbove(list []Exchange) bool {
	return len(list) > 0 && (st.down > 0 || st.At(list) < len(list)-1)
}

// HasBelow reports whether more conversation lines continue below the current window.
func (st *Stack) HasBelow(list []Exchange, body func(Exchange) []Line) bool {
	return st.rows > 0 && len(st.lines(list, st.rows+1, body)) > st.rows
}

// fitsWhole reports whether the entire conversation fits within st.rows lines.
// It stops as soon as total exceeds st.rows so long conversations stay lazy.
func (st *Stack) fitsWhole(list []Exchange, body func(Exchange) []Line) bool {
	if st.rows <= 0 || len(list) == 0 {
		return true
	}
	total := 0
	for i := len(list) - 1; i >= 0; i-- {
		total += len(block(list, i, body))
		if total > st.rows {
			return false
		}
	}
	return true
}

// Scroll goes down n lines, or up. It is false when nothing moved.
func (st *Stack) Scroll(list []Exchange, n int, body func(Exchange) []Line) bool {
	if len(list) == 0 {
		return false
	}
	if n > 0 && st.fitsWhole(list, body) {
		return false
	}
	at, down := st.At(list), st.down
	if n > 0 {
		keep := st.least()
		n = min(n, len(st.lines(list, keep+n, body))-keep)
		if n <= 0 {
			return false
		}
	}
	for down += n; down < 0 && at < len(list)-1; {
		at++
		down += len(block(list, at, body))
	}
	for down = max(0, down); at > 0; at-- {
		size := len(block(list, at, body))
		if down < size {
			break
		}
		down -= size
	}
	moved := at != st.At(list) || down != st.down
	st.down, st.placed = down, st.placed && !moved
	st.keep(list, at)
	return moved
}

// least is how many lines stay on screen at the end of the list.
func (st *Stack) least() int {
	if !st.pastEnd {
		return st.rows
	}
	rows := max(1, st.rows)
	return min(rows, 1+pagelist.EffectiveScrolloff(rows, st.scrolloff))
}

// Settle fits the place to a screen of so many rows.
func (st *Stack) Settle(list []Exchange, rows int, body func(Exchange) []Line) {
	st.rows = rows
	if len(list) == 0 {
		return
	}
	at := st.At(list)
	lines := block(list, at, body)
	if st.seek && rows > 0 {
		if mark := slices.IndexFunc(lines, Line.Marked); mark >= rows-2 {
			st.down = mark - 2
		}
		st.seek = false
	}
	st.down = max(0, min(st.down, len(lines)-1))
	st.keep(list, at)
	if !st.placed && st.fitsWhole(list, body) {
		st.turnID, st.down = "", 0
		return
	}
	if short := st.least() - len(st.lines(list, st.least(), body)); short > 0 && !st.placed {
		st.Scroll(list, -short, body)
	}
}
