package motion

import "testing"

func TestGridLandsAndKnowsItsEdges(t *testing.T) {
	// 0 1 2 / 3 4 5 / 6
	g := NewGrid(4, 7, 2, 3).WithView(3, 6)
	for unit, want := range map[string]int{
		"item": 5, "column": 5, "first": 0, "last": 6, "start": 3, "end": 5, "half": 7, "screen": 10,
		"viewport_top": 3, "viewport_mid": 5, "viewport_bottom": 6, "other": 4,
	} {
		if got := g.To(unit, 1); got != want {
			t.Errorf("%s leads to %d, want %d", unit, got, want)
		}
	}
	if got := g.Down(-1); got != 1 {
		t.Errorf("one row up is %d, want 1", got)
	}
	for _, c := range []struct {
		at, size, cols, step int
		row, column          bool
	}{
		{4, 7, 3, 1, false, false}, {1, 7, 3, -1, true, false}, {6, 7, 3, 1, true, true},
		{3, 7, 3, -1, false, true}, {0, 3, 1, -1, true, true}, {1, 3, 1, 1, false, true},
		{0, 0, 1, 1, true, true}, {0, 0, 1, 0, false, false},
	} {
		g := NewGrid(c.at, c.size, 2, c.cols)
		if row, column := g.AtRowEdge(c.step), g.AtColumnEdge(c.step); row != c.row || column != c.column {
			t.Errorf("%+v: edges %v %v", c, row, column)
		}
	}
}
