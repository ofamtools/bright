package presenter

import (
	"fmt"
	"reflect"
	"testing"

	"bright/internal/tui/value"
)

// rows are a Dataset of any size that counts how many items it made. Every tenth is the parent of the nine
// behind it.
type rows struct {
	n    int
	made *int
}

func (r rows) Len() int            { return r.n }
func (r rows) Ref(i int) value.Ref { return value.Ref{Kind: "x", ID: fmt.Sprint(i)} }
func (r rows) Parent(i int) (int, bool) {
	return i - i%10, i%10 != 0
}
func (r rows) Value(i int, p string) value.FieldValue {
	switch p {
	case "size":
		return value.IntOf(i % 7)
	case "lines":
		return value.IntOf(1 + i%2)
	case "part":
		return value.IntOf(i / 5)
	}
	return value.TextOf(fmt.Sprintf("row %05d", i))
}
func (r rows) Item(i int) ItemPresenter {
	*r.made++
	return NewItem(value.Record{Ref: r.Ref(i), Fields: []value.Field{{Name: "title", Value: r.Value(i, "title")}}}, value.NounDef{}, nil, nil)
}

func data(n int) (value.Loaded[Dataset], *int) {
	made := new(int)
	return value.Loaded[Dataset]{Value: rows{n, made}, State: value.Ready}, made
}

func TestAWindowMakesOnlyTheRowsInView(t *testing.T) {
	for name, make := range map[string]func(value.Loaded[Dataset], value.RegionState, Shape) CollectionPresenter{
		"list": NewList, "table": NewTable, "outline": NewOutline,
	} {
		d, made := data(50_000)
		c := make(d, value.RegionState{Cursor: "x:25000"}, Shape{Scrolloff: 3})
		if _, got := c.Window(40); len(got) != 40 || *made != 40 {
			t.Errorf("%s: %d rows in view and %d made, want 40", name, len(got), *made)
		}
		*made = 0
		c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionFilter, Value: value.TextOf("row")})
		if *made != 0 || c.Count() != 50_000 {
			t.Errorf("%s: the filter made %d rows and lists %d", name, *made, c.Count())
		}
	}
}

func TestAStepLeavesTheOldPresenterAlone(t *testing.T) {
	d, _ := data(100)
	c := NewList(d, value.RegionState{}, Shape{})
	before := c.State()
	down, _, _ := c.Transition(value.UIMotion{Kind: value.MotionMove, By: 50, Height: 10})
	up, _, _ := down.Transition(value.UIMotion{Kind: value.MotionMove, By: -1, Height: 10})
	a, _ := down.Window(10)
	b, _ := up.Window(10)
	if a.First != 41 || b.First != 41 {
		t.Errorf("the view begins at %d and then at %d, want 41 for both", a.First, b.First)
	}
	if !reflect.DeepEqual(c.State(), before) {
		t.Error("the old presenter changed")
	}
	if f, _ := NewList(d, up.State(), Shape{}).Focused(); f.Ref().ID != "49" {
		t.Errorf("it comes back to %v, not to 49", f.Ref())
	}
}

func TestTallRowsAndHeadingsTakeTheirLines(t *testing.T) {
	d, _ := data(100)
	c := NewList(d, value.RegionState{}, Shape{Lines: "lines", Group: "part", HeadingLines: 1, Gap: 1})
	// a heading and 1+2+1+2+1, then an empty line, a heading and 2
	win, items := c.Window(12)
	if len(items) != 6 || win.After != 94 {
		t.Errorf("%d rows in 12 lines and %d behind them", len(items), win.After)
	}
	win, items = c.Window(10)
	partial := value.Find(items[len(items)-1].Facts(), "partial")
	if len(items) != 6 || win.After != 95 || !partial.Holds() {
		t.Errorf("the heading of a row that does not fit is still offered: %d %d", len(items), win.After)
	}
	c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionMove, By: 2, Name: "section"})
	if f, _ := c.Focused(); f.Ref().ID != "10" {
		t.Errorf("two sections on is %v", f.Ref())
	}
}

func TestATableSortsBySizeAndThenTheOtherWay(t *testing.T) {
	d, _ := data(20)
	c := NewTable(d, value.RegionState{}, Shape{})
	for _, want := range []string{"0", "6"} {
		c, _, _ = c.Transition(value.UIMotion{Kind: value.MotionSort, Name: "size"})
		top, _, _ := c.Transition(value.UIMotion{Kind: value.MotionMove, By: -99, Height: 1})
		if _, items := top.Window(1); items[0].Ref().ID != want {
			t.Errorf("the first one is %v, want %s", items[0].Ref(), want)
		}
	}
	if s := c.State().Sort; len(s) != 1 || !s[0].Descending {
		t.Errorf("sorted by %v", s)
	}
}

func TestAnOutlineFolds(t *testing.T) {
	d, _ := data(30)
	c, _, _ := NewOutline(d, value.RegionState{}, Shape{}).Transition(value.UIMotion{Kind: value.MotionFold, To: value.Ref{Kind: "x", ID: "0"}})
	_, items := c.Window(3)
	if depth, _ := value.Find(items[2].Facts(), "depth").Int(); c.Count() != 21 || items[1].Ref().ID != "10" || depth != 1 {
		t.Errorf("%d rows, the second is %v, the third is %d deep", c.Count(), items[1].Ref(), depth)
	}
	if c = NewOutline(d, value.RegionState{}, Shape{Outline: OutlineRules{Closed: true}}); c.Count() != 3 {
		t.Errorf("%d rows while all are closed, want 3", c.Count())
	}
}

func TestASplitFollowsItsLeftSide(t *testing.T) {
	l, _ := data(5)
	r, _ := data(7)
	left, right := NewList(l, value.RegionState{}, Shape{}), NewList(r, value.RegionState{}, Shape{})
	s := NewSplit(left, right, value.RegionState{})
	for _, m := range []value.UIMotion{{Kind: value.MotionMove, By: 2}, {Kind: value.MotionSwitch, Name: "right"}, {Kind: value.MotionMove, By: 4}} {
		s, _, _ = s.Transition(m)
	}
	if f, _ := s.Focused(); f.Ref().ID != "2" || s.Count() != 7 || !s.(CompositePresenter).Parts()[1].Active {
		t.Errorf("about %v, with %d rows on the active side", f.Ref(), s.Count())
	}
	if tabs := NewTabs(value.RegionState{Tab: "b"}, Named{Name: "a", Of: left}, Named{Name: "b", Of: right}); tabs.Count() != 7 || tabs.State().Tab != "b" {
		t.Errorf("the tab %q has %d rows", tabs.State().Tab, tabs.Count())
	}
}

func TestAFormTellsClearedFromUntouched(t *testing.T) {
	specs := []value.Property{{Name: "a"}, {Name: "b", Required: true}}
	f := NewForm(value.Ref{Kind: "x", ID: "1"}, specs, []value.Field{{Name: "a", Value: value.TextOf("old")}}, nil, value.RegionState{})
	f, _, _ = f.Transition(value.UIMotion{Kind: value.MotionSet, Name: "a", Value: value.NullValue()})
	if _, ops, _ := f.Transition(value.UIMotion{Kind: value.MotionSubmit}); len(ops) > 0 {
		t.Error("it is handed over although b needs a value")
	}
	f, _, _ = f.Transition(value.UIMotion{Kind: value.MotionSet, Name: "b", Value: value.TextOf("new")})
	_, ops, _ := f.Transition(value.UIMotion{Kind: value.MotionSubmit})
	if len(ops) != 1 {
		t.Fatalf("%d changes", len(ops))
	}
	if set := ops[0].(value.OpPatch).Set; len(set) != 2 || set[0].Value.Kind() != value.Null {
		t.Errorf("it changes %v", set)
	}
}
