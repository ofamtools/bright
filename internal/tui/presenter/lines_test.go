package presenter

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"bright/internal/tui/value"
)

// tall is an outline of rows with any number of lines.
type tall struct {
	parents, lines, above []int
	caret                 int // -1 while nothing is edited
}

func (d tall) Len() int                 { return len(d.lines) }
func (d tall) Ref(i int) value.Ref      { return value.Ref{ID: fmt.Sprint(i)} }
func (d tall) Parent(i int) (int, bool) { return d.parents[i], d.parents[i] >= 0 }
func (d tall) Item(i int) ItemPresenter {
	return NewItem(value.Record{Ref: d.Ref(i)}, value.NounDef{}, nil, nil)
}

func (d tall) Value(i int, p string) value.FieldValue {
	switch {
	case p == "lines":
		return value.IntOf(d.lines[i])
	case p == "active":
		return value.IntOf(d.lines[i] * 3)
	case p == "above":
		return value.IntOf(d.above[i])
	case p == "caret" && d.caret >= 0:
		return value.IntOf(d.caret)
	}
	return value.FieldValue{}
}

func outlineOf(d tall, scrolloff, pins int) CollectionPresenter {
	return NewOutline(value.Loaded[Dataset]{Value: d, State: value.Ready}, value.RegionState{}, Shape{
		Lines: "lines", Scrolloff: scrolloff, Tall: TallRows{On: true, Above: "above", Active: "active", Caret: "caret", Pins: pins},
	})
}

// A view is bound before it is laid out. This is why the cursor is in sight all the same: the lines of each row
// are known to the presenter, which gives the view the rows that show and the line to begin at.
func TestTheCursorIsAlwaysInSightAmongTallRows(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 400 {
		d, height := tall{caret: -1}, 1+r.IntN(20)
		for i := range 1 + r.IntN(40) {
			parent := -1
			if i > 0 && r.IntN(3) > 0 {
				parent = r.IntN(i)
				for p := i - 1; p >= 0; p = d.parents[p] { // a row belongs to the one before it, or to one that holds that
					if parent = p; r.IntN(2) == 0 {
						break
					}
				}
			}
			d.parents, d.lines, d.above = append(d.parents, parent), append(d.lines, 1+r.IntN(9)), append(d.above, r.IntN(4))
		}
		c := outlineOf(d, r.IntN(5), r.IntN(4))
		for step := range 60 {
			m := value.UIMotion{Kind: value.MotionMove, By: r.IntN(3) - 1, Name: "lines", Height: height}
			switch r.IntN(6) {
			case 0:
				m.Name, m.By = "", r.IntN(30)-15
			case 1:
				m = value.UIMotion{Kind: value.MotionFold, To: d.Ref(r.IntN(d.Len())), Height: height}
			case 2:
				height = 1 + r.IntN(20)
				m.Height = height
			}
			c, _, _ = c.Transition(m)
			if d.caret = -1; r.IntN(3) == 0 {
				d.caret = r.IntN(30)
			}
			c = NewOutline(value.Loaded[Dataset]{Value: d, State: value.Ready}, c.State(), c.(collection).shape)
			c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionMove, Height: height})
			if err := inSight(c, height, d.caret); err != "" {
				t.Fatalf("round %d, step %d, %d lines: %s", round, step, height, err)
			}
		}
	}
}

// inSight adds up the lines as a view does.
func inSight(c CollectionPresenter, height, caret int) string {
	win, items := c.Window(height)
	_, pinned := c.(PinnedPresenter).Pinned(height)
	if len(items)+len(pinned) > height+1 {
		return fmt.Sprintf("%d rows and %d pins are made", len(items), len(pinned))
	}
	y := len(pinned) - win.Top
	for _, it := range items {
		facts := it.Facts()
		lines, _ := value.Find(facts, "lines").Int()
		space, _ := value.Find(facts, "space").Int()
		from := y + int(space)
		y = from + int(lines)
		if !value.Find(facts, "focused").Holds() {
			continue
		}
		if caret >= 0 {
			from += min(caret, int(lines)-1)
			if from < len(pinned) || from >= height {
				return fmt.Sprintf("the caret is on line %d, below %d pins", from, len(pinned))
			}
		} else if y <= len(pinned) || from >= height {
			return fmt.Sprintf("the cursor is on the lines from %d to %d, below %d pins", from, y, len(pinned))
		}
		return ""
	}
	return "the row with the cursor is not there"
}

func TestAStepGoesThroughATallRowFirst(t *testing.T) {
	c := outlineOf(tall{parents: []int{-1, -1}, lines: []int{4, 1}, above: []int{0, 0}, caret: -1}, 0, 0) // the first one has 12 lines now
	at := func(by int) (int, int) {
		c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionMove, By: by, Name: "lines", Height: 10})
		return c.State().At, c.State().TopLine
	}
	at(0)
	for i, want := range [][2]int{{0, 1}, {0, 2}, {1, 0}} { // then the row above is low again, and all fits
		if row, line := at(1); row != want[0] || line != want[1] {
			t.Errorf("step %d: row %d from line %d, want %v", i+1, row, line, want)
		}
	}
}

func TestParentsStayAboveTheView(t *testing.T) {
	d := tall{caret: -1}
	for i := range 40 {
		d.parents, d.lines, d.above = append(d.parents, min(i, 5)-1), append(d.lines, 1), append(d.above, 0)
	}
	c, _, _ := outlineOf(d, 0, 3).Transition(value.UIMotion{Kind: value.MotionMove, By: 30, Height: 10})
	at, _ := c.(PinnedPresenter).Pinned(10)
	win, _ := c.Window(10)
	if fmt.Sprint(at) != "[2 3 4]" || win.First != 24 || win.After != 9 {
		t.Errorf("%v is pinned above the rows from %d, with %d after them", at, win.First, win.After)
	}
	if at, _ := c.(PinnedPresenter).Pinned(2); len(at) != 0 {
		t.Errorf("%v is pinned where there is no room", at)
	}
}

func TestAWindowOfTallRowsMakesOnlyTheRowsInView(t *testing.T) {
	d, made := data(50_000)
	c := NewOutline(d, value.RegionState{}, Shape{Lines: "lines", Scrolloff: 3, Tall: TallRows{On: true, Pins: 3}})
	c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionMove, By: 25_005, Height: 40})
	*made = 0
	if _, got := c.Window(40); len(got) == 0 || *made > 41 {
		t.Errorf("%d rows in view and %d made", len(got), *made)
	}
}
