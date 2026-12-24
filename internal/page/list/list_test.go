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

func TestViewRangeFixedHeights(t *testing.T) {
	var l List
	// Empty list returns (0, 0).
	if top, bot := l.ViewRange(0); top != 0 || bot != 0 {
		t.Fatalf("empty ViewRange = (%d,%d), want (0,0)", top, bot)
	}
	// Before Settle, ViewRange falls back to the entire list [0, n-1].
	if top, bot := l.ViewRange(8); top != 0 || bot != 7 {
		t.Fatalf("unsettled ViewRange(8) = (%d,%d), want (0,7)", top, bot)
	}
	// Fixed visible window of 4 rows out of 12.
	l.Select(0, 12)
	l.Settle(12, 4)
	if top, bot := l.ViewRange(12); top != 0 || bot != 3 {
		t.Fatalf("top ViewRange = (%d,%d), want (0,3)", top, bot)
	}
	// Jump to bottom; viewport shifts to [8, 11].
	l.Select(11, 12)
	l.Settle(12, 4)
	if top, bot := l.ViewRange(12); top != 8 || bot != 11 {
		t.Fatalf("bottom ViewRange = (%d,%d), want (8,11)", top, bot)
	}
	// Moving within [8, 11] keeps the viewport stationary.
	l.Select(8, 12)
	l.Settle(12, 4)
	if top, bot := l.ViewRange(12); top != 8 || bot != 11 {
		t.Fatalf("in-view move ViewRange = (%d,%d), want (8,11)", top, bot)
	}
	// List shorter than visible window clamps bottom to n-1.
	l.Select(1, 3)
	l.Settle(3, 10)
	if top, bot := l.ViewRange(3); top != 0 || bot != 2 {
		t.Fatalf("short list ViewRange = (%d,%d), want (0,2)", top, bot)
	}
}

func TestViewRangeVariableHeights(t *testing.T) {
	heights := []int{3, 4, 2, 5, 3, 2}
	hFn := func(row int, _ bool) int { return heights[row] }

	var l List
	l.Select(0, len(heights))
	// 10 lines from row 0: rows 0 (3) + 1 (4) + 2 (2) = 9 <= 10; row 3 (+5 = 14) doesn't fit -> [0, 2].
	l.SettleHeights(len(heights), 10, hFn)
	if top, bot := l.ViewRange(len(heights)); top != 0 || bot != 2 {
		t.Fatalf("variable top ViewRange = (%d,%d), want (0,2)", top, bot)
	}

	// Scroll to row 4: rows 2 (2) + 3 (5) + 4 (3) = 10 -> top=2, and row 5 (+2=12>10) doesn't fit -> [2, 4].
	l.Select(4, len(heights))
	l.SettleHeights(len(heights), 10, hFn)
	if top, bot := l.ViewRange(len(heights)); top != 2 || bot != 4 {
		t.Fatalf("variable mid ViewRange = (%d,%d), want (2,4)", top, bot)
	}

	// Single taller row exceeding viewport still includes itself [3, 3].
	l.Select(3, len(heights))
	l.SettleHeights(len(heights), 2, hFn)
	if top, bot := l.ViewRange(len(heights)); top != 3 || bot != 3 {
		t.Fatalf("oversized row ViewRange = (%d,%d), want (3,3)", top, bot)
	}

	// First-row heading overhead reduces visible span accordingly.
	l.Reset()
	l.Select(0, 6)
	l.SettleHeights(6, 6, func(_ int, first bool) int {
		if first {
			return 4
		}
		return 1
	})
	if top, bot := l.ViewRange(6); top != 0 || bot != 2 {
		t.Fatalf("taller-first ViewRange = (%d,%d), want (0,2)", top, bot)
	}

	// Empty list resets viewEnd cleanly.
	l.SettleHeights(0, 10, hFn)
	if top, bot := l.ViewRange(0); top != 0 || bot != 0 {
		t.Fatalf("empty variable ViewRange = (%d,%d), want (0,0)", top, bot)
	}
}

func TestWrapMove(t *testing.T) {
	var l List
	// Empty list stays at 0.
	l.WrapMove(1, 0)
	if l.At(0) != 0 {
		t.Fatalf("empty WrapMove(1, 0) = %d, want 0", l.At(0))
	}
	l.WrapMove(-1, 0)
	if l.At(0) != 0 {
		t.Fatalf("empty WrapMove(-1, 0) = %d, want 0", l.At(0))
	}

	// Single-item list always stays at 0.
	l.WrapMove(1, 1)
	if l.At(1) != 0 {
		t.Fatalf("single WrapMove(1, 1) = %d, want 0", l.At(1))
	}
	l.WrapMove(-1, 1)
	if l.At(1) != 0 {
		t.Fatalf("single WrapMove(-1, 1) = %d, want 0", l.At(1))
	}

	// Forward wrap from bottom -> 0.
	l.Select(4, 5)
	l.WrapMove(1, 5)
	if l.At(5) != 0 {
		t.Fatalf("bottom+1 = %d, want 0", l.At(5))
	}
	// Backward wrap from 0 -> bottom.
	l.WrapMove(-1, 5)
	if l.At(5) != 4 {
		t.Fatalf("top-1 = %d, want 4", l.At(5))
	}
	// Multi-step positive and negative counts.
	l.WrapMove(3, 5) // (4+3)%5 = 2
	if l.At(5) != 2 {
		t.Fatalf("4+3 wrap = %d, want 2", l.At(5))
	}
	l.WrapMove(-8, 5) // (2-8) mod 5 = 4
	if l.At(5) != 4 {
		t.Fatalf("2-8 wrap = %d, want 4", l.At(5))
	}
	// Out-of-range cursor clamps before wrapping.
	l.cursor = 99
	l.WrapMove(1, 5) // clamp(99,5)=4 -> (4+1)%5 = 0
	if l.At(5) != 0 {
		t.Fatalf("clamped bottom+1 = %d, want 0", l.At(5))
	}
}

func TestJumpRootIndex(t *testing.T) {
	// Tree layout: roots at indices 0, 3, 6; children at 1, 2, 4, 5, 7.
	roots := map[int]bool{0: true, 3: true, 6: true}
	isRoot := func(i int) bool { return roots[i] }
	const n = 8

	cases := []struct {
		name  string
		cur   int
		n     int
		delta int
		fn    func(int) bool
		want  int
	}{
		{"forward from root", 0, n, 1, isRoot, 3},
		{"forward from child", 1, n, 1, isRoot, 3},
		{"forward from deep child", 5, n, 1, isRoot, 6},
		{"forward with count 2", 0, n, 2, isRoot, 6},
		{"forward clamped at last root", 6, n, 1, isRoot, 6},
		{"forward from trailing child stays when no next root", 7, n, 1, isRoot, 7},
		{"forward count overshoots clamps to last root", 1, n, 10, isRoot, 6},
		{"backward from root", 6, n, -1, isRoot, 3},
		{"backward from child lands on its own root", 5, n, -1, isRoot, 3},
		{"backward from child with count 2", 5, n, -2, isRoot, 0},
		{"backward clamped at first root", 0, n, -1, isRoot, 0},
		{"backward count overshoots clamps to first root", 7, n, -10, isRoot, 0},
		{"delta zero returns clamped cur", 4, n, 0, isRoot, 4},
		{"empty list", 0, 0, 1, isRoot, 0},
		{"nil predicate returns clamped cur", 2, n, 1, nil, 2},
		{"no roots at all stays on cur", 3, n, 1, func(int) bool { return false }, 3},
		{"folded tree all roots consecutive", 0, 3, 1, func(int) bool { return true }, 1},
		{"folded tree backward from last", 2, 3, -2, func(int) bool { return true }, 0},
		{"out of bounds cur clamps before jumping", 99, n, -1, isRoot, 6},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := JumpRootIndex(tc.cur, tc.n, tc.delta, tc.fn); got != tc.want {
				t.Errorf("JumpRootIndex(%d, %d, %d) = %d, want %d", tc.cur, tc.n, tc.delta, got, tc.want)
			}
		})
	}
}
