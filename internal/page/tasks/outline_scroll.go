package tasks

import (
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// outlineScroll is where the list of tasks is scrolled to, by lines and not by rows. The presenter of the
// outline finds that place, so that a tall task never makes the list jump and scrolls through line by line.
type outlineScroll struct {
	state   value.RegionState
	size    value.Size // of the last layout; zero before the first
	viewTop int
	viewBot int
	margin  int
	pastEnd bool
	rows    int // how many there were at the last layout
}

func (o *outlineScroll) reset() { *o = outlineScroll{margin: o.margin, pastEnd: o.pastEnd} }

func (o *outlineScroll) setScroll(scrolloff int, pastEnd bool) {
	o.margin, o.pastEnd = max(0, scrolloff), pastEnd
}

func (o outlineScroll) topLine() int { return o.state.TopLine }

func (o outlineScroll) lastSize() (w, h int, ok bool) {
	return o.size.W, o.size.H, o.size.W > 0 && o.size.H > 0
}

func (o outlineScroll) viewRange(n int) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	if o.size == (value.Size{}) {
		return 0, n - 1
	}
	top := clamp(o.viewTop, n)
	return top, max(top, clamp(o.viewBot, n))
}

// present shows the rows of a list as an outline that is scrolled to here.
func (o outlineScroll) present(rows outlineLines, pins int) presenter.CollectionPresenter {
	st := o.state
	st.Cursor, st.At = "", rows.at()
	return presenter.NewOutline(value.Loaded[presenter.Dataset]{Value: rows, State: value.Ready}, st, presenter.Shape{
		Lines: "lines", Scrolloff: o.margin, ScrollPastEnd: o.pastEnd, Tall: presenter.TallRows{On: true, Above: "above", Caret: "caret", Pins: pins},
	})
}

// settle brings the task under the cursor into sight.
func (o *outlineScroll) settle(rows outlineLines, size value.Size, pins int) {
	if o.pastEnd && (rows.Len() != o.rows || size.H != o.size.H) { // tasks that fit now are not left out of sight above
		o.pastEnd = false
		next, _, _ := o.present(rows, pins).Transition(value.UIMotion{Kind: value.MotionMove, Height: size.H})
		o.state, o.pastEnd = next.State(), true
	}
	next, _, _ := o.present(rows, pins).Transition(value.UIMotion{Kind: value.MotionMove, Height: size.H})
	o.state, o.size, o.rows = next.State(), size, rows.Len()
	if rows.isEdited() {
		next = o.present(rows, 0)
	}
	win, _ := next.Window(size.H)
	o.viewTop, o.viewBot = win.First, win.Total-win.After-1
	if win.First >= win.Total || o.viewBot < win.First {
		o.viewTop, o.viewBot = rows.at(), rows.at()
	}
}

// nudge scrolls one line when the step to target would leave a task that goes on out of sight. It says
// whether it did.
func (o *outlineScroll) nudge(rows outlineLines, size value.Size, pins, target int) bool {
	next, _, _ := o.present(rows, pins).Transition(value.UIMotion{Kind: value.MotionMove, Name: "lines", By: clamp(target, rows.Len()) - rows.at(), Height: size.H})
	st := next.State()
	if st.At != rows.at() || st.TopLine == o.state.TopLine {
		return false
	}
	o.state, o.size = st, size
	return true
}

// scrollPast scrolls on by some lines while the cursor is on the last task, until only that task's last
// line and the margin, or the pinned rows above it, are in sight.
func (o *outlineScroll) scrollPast(rows outlineLines, size value.Size, pins, lines int) {
	if !o.pastEnd || lines <= 0 || rows.Len() == 0 || rows.at() != rows.Len()-1 {
		return
	}
	keep := list.EffectiveScrolloff(size.H, o.margin)
	if most := rows.height() - 1 - max(keep, min(rows.depth(rows.at()), pins, size.H-2)); o.state.TopLine < most {
		o.state.TopLine = min(o.state.TopLine+lines, most)
		o.settle(rows, size, pins)
	}
}

// outlineLines are the heights of the rows of a list, for its presenter. The rows themselves are drawn from
// their layout.
type outlineLines struct {
	ids                  []string
	above, lines, parent []int // parent counts from 1; 0 is none
	cur, caret           int   // caret is the line of the caret in the row under the cursor, or -1
}

func (l outlineLines) at() int { return l.cur }

// height is the lines of all rows together, with the space between them.
func (l outlineLines) height() (sum int) {
	for i, n := range l.lines {
		if sum += max(1, n); i > 0 {
			sum += l.above[i]
		}
	}
	return sum
}

// depth is how many rows hold row i.
func (l outlineLines) depth(i int) (n int) {
	for p, ok := l.Parent(i); ok; p, ok = l.Parent(p) {
		n++
	}
	return n
}

func (l outlineLines) isEdited() bool                   { return l.caret >= 0 }
func (l outlineLines) Len() int                         { return len(l.ids) }
func (l outlineLines) Ref(i int) value.Ref              { return value.Ref{ID: l.ids[i]} }
func (l outlineLines) Parent(i int) (int, bool)         { return l.parent[i] - 1, l.parent[i] > 0 }
func (l outlineLines) Item(int) presenter.ItemPresenter { return nil }
func (l outlineLines) Value(i int, property string) value.FieldValue {
	switch {
	case property == "lines":
		return value.IntOf(l.lines[i])
	case property == "above":
		return value.IntOf(l.above[i])
	case property == "caret" && i == l.cur && l.caret >= 0:
		return value.IntOf(l.caret)
	}
	return value.FieldValue{}
}
