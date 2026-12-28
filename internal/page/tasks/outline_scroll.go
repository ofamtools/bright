package tasks

import (
	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
)

// outlineScroll is where the list of tasks is scrolled to, by lines and not by rows. The presenter of the
// outline finds that place, so that a tall task never makes the list jump and scrolls through line by line.
type outlineScroll struct {
	state   value.RegionState
	size    value.Size // of the last layout; zero before the first
	viewTop int
	viewBot int
	margin  int
}

func (o *outlineScroll) reset() { *o = outlineScroll{margin: o.margin} }

func (o *outlineScroll) setScrolloff(n int) { o.margin = max(0, n) }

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
		Lines: "lines", Scrolloff: o.margin, Tall: presenter.TallRows{On: true, Above: "above", Caret: "caret", Pins: pins},
	})
}

// settle brings the task under the cursor into sight.
func (o *outlineScroll) settle(rows outlineLines, size value.Size, pins int) {
	next, _, _ := o.present(rows, pins).Transition(value.UIMotion{Kind: value.MotionMove, Height: size.H})
	o.state, o.size = next.State(), size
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

// outlineLines are the heights of the rows of a list, for its presenter. The rows themselves are drawn from
// their layout.
type outlineLines struct {
	ids                  []string
	above, lines, parent []int // parent counts from 1; 0 is none
	cur, caret           int   // caret is the line of the caret in the row under the cursor, or -1
}

func (l outlineLines) at() int                          { return l.cur }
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
