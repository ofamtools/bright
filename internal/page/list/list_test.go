package list

import "testing"

func TestSettleKeepsCursorInView(t *testing.T) {
	var l List
	l.Select(7, 10)
	l.Settle(10, 3)
	if l.At(10) != 7 || l.Top() != 5 {
		t.Fatalf("cursor %d top %d, want 7 and 5", l.At(10), l.Top())
	}
	l.Move(-4, 10)
	l.Settle(10, 3)
	if l.Top() != 3 {
		t.Fatalf("top %d after moving up, want 3", l.Top())
	}
	l.Settle(0, 3) // a filter matched nothing
	l.Settle(10, 3)
	if l.At(10) != 3 {
		t.Fatalf("cursor %d after rows returned, want 3", l.At(10))
	}
	l.Settle(2, 3)
	if l.At(2) != 1 || l.Top() != 0 {
		t.Fatalf("cursor %d top %d in a shorter list, want 1 and 0", l.At(2), l.Top())
	}
}

func TestSettleHeights(t *testing.T) {
	heights := []int{5, 2, 9, 3}
	var l List
	l.Select(3, 4)
	l.SettleHeights(4, 12, func(i int, _ bool) int { return heights[i] })
	if l.Top() != 2 {
		t.Fatalf("top %d, want 2: rows 2 and 3 fill the 12 lines", l.Top())
	}
	l.SettleHeights(4, 1, func(i int, _ bool) int { return heights[i] })
	if l.Top() != 3 {
		t.Fatalf("top %d, want the cursor's row when nothing fits", l.Top())
	}
}

func TestSettleHeightsWithATallerFirstRow(t *testing.T) {
	var l List
	l.Select(5, 6)
	l.SettleHeights(6, 6, func(_ int, first bool) int {
		if first {
			return 4 // a repeated heading
		}
		return 1
	})
	if l.Top() != 3 {
		t.Fatalf("top %d, want 3: a first row of 4 lines and two more fill the 6 lines", l.Top())
	}
}

func TestScrollHeightsKeepsTheCursorRow(t *testing.T) {
	var l List
	one := func(int, bool) int { return 1 }
	l.Select(5, 6)
	l.ScrollHeights(3, 2, one)
	if l.At(3) != 2 || l.Top() != 1 {
		t.Fatalf("cursor %d top %d in a shorter list, want 2 and 1", l.At(3), l.Top())
	}
	if l.At(6) != 5 {
		t.Fatalf("cursor %d after the list grew back, want 5", l.At(6))
	}
}
