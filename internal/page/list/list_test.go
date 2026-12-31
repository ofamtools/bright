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

func TestEffectiveScrolloff(t *testing.T) {
	cases := []struct {
		name      string
		visible   int
		scrolloff int
		want      int
	}{
		{"opt-out zero", 20, 0, 0},
		{"negative clamped to zero", 20, -3, 0},
		{"zero height", 0, 3, 0},
		{"height 1", 1, 3, 0},
		{"height 2", 2, 3, 0},
		{"height 3 clamps to 1", 3, 3, 1},
		{"height 4 clamps to 1", 4, 3, 1},
		{"height 5 clamps to 2", 5, 3, 2},
		{"height 6 equals 2*scrolloff clamps to 2", 6, 3, 2},
		{"height 7 keeps full scrolloff 3", 7, 3, 3},
		{"height 10 with huge scrolloff clamps to 4", 10, 99, 4},
		{"height 11 with huge scrolloff clamps to 5", 11, 99, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveScrolloff(tc.visible, tc.scrolloff); got != tc.want {
				t.Errorf("EffectiveScrolloff(%d, %d) = %d, want %d", tc.visible, tc.scrolloff, got, tc.want)
			}
		})
	}
}

func TestScrolloffDownUpReversalAndBoundaries(t *testing.T) {
	const total, vis, so = 30, 10, 3

	// Table-driven single-step transitions covering downward, bottom edge,
	// reversal upward (no opposite-border hugging!), top edge, mid-list reversal,
	// and scrolloff=0 opt-out.
	type step struct {
		cursor   int
		wantTop  int
		wantVTop int
		wantVBot int
	}
	runs := []struct {
		name      string
		scrolloff int
		steps     []step
	}{
		{
			name:      "downward holds until margin then scrolls to bottom edge",
			scrolloff: so,
			steps: []step{
				{0, 0, 0, 9},
				{1, 0, 0, 9},
				{2, 0, 0, 9},
				{3, 0, 0, 9},
				{4, 0, 0, 9},
				{5, 0, 0, 9},
				{6, 0, 0, 9}, // distance to bottom = 3 == scrolloff, still no scroll
				{7, 1, 1, 10},
				{8, 2, 2, 11},
				{25, 19, 19, 28},
				{26, 20, 20, 29}, // maxTop reached with 3 rows below
				{27, 20, 20, 29}, // < scrolloff from true bottom
				{28, 20, 20, 29},
				{29, 20, 20, 29}, // cleanly reaches len-1
			},
		},
		{
			name:      "reversal upward from bottom moves freely without hugging bottom border",
			scrolloff: so,
			steps: []step{
				{29, 20, 20, 29},
				{28, 20, 20, 29},
				{27, 20, 20, 29},
				{26, 20, 20, 29},
				{25, 20, 20, 29},
				{24, 20, 20, 29},
				{23, 20, 20, 29}, // distance to top = 3 == scrolloff, still stationary!
				{22, 19, 19, 28}, // crosses top margin -> scrolls up by 1
				{21, 18, 18, 27},
				{3, 0, 0, 9}, // top boundary reached with 3 rows above
				{2, 0, 0, 9}, // < scrolloff from true top
				{1, 0, 0, 9},
				{0, 0, 0, 9}, // cleanly reaches index 0
			},
		},
		{
			name:      "mid-list reversal down then up then down never hugs opposite border",
			scrolloff: so,
			steps: []step{
				{15, 9, 9, 18}, // scrolled down: 3 below (16,17,18)
				{14, 9, 9, 18}, // reverse up: viewport stays at 9
				{13, 9, 9, 18}, // still stationary
				{12, 9, 9, 18}, // at top margin (distance 3): still stationary
				{11, 8, 8, 17}, // scrolls up by 1
				{12, 8, 8, 17}, // reverse back down: viewport stays at 8
				{13, 8, 8, 17}, // still stationary
				{14, 8, 8, 17}, // at bottom margin (distance 3): still stationary
				{15, 9, 9, 18}, // scrolls down by 1
			},
		},
		{
			name:      "opt-out scrolloff=0 scrolls only at viewport edges",
			scrolloff: 0,
			steps: []step{
				{0, 0, 0, 9},
				{9, 0, 0, 9},
				{10, 1, 1, 10},
				{29, 20, 20, 29},
				{20, 20, 20, 29},
				{19, 19, 19, 28},
			},
		},
	}

	for _, run := range runs {
		t.Run(run.name, func(t *testing.T) {
			var l List
			l.SetScrolloff(run.scrolloff)
			for i, st := range run.steps {
				l.Select(st.cursor, total)
				l.Settle(total, vis)
				vt, vb := l.ViewRange(total)
				if l.Top() != st.wantTop || vt != st.wantVTop || vb != st.wantVBot {
					t.Fatalf("step %d (cursor=%d): top=%d view=[%d,%d], want top=%d view=[%d,%d]",
						i, st.cursor, l.Top(), vt, vb, st.wantTop, st.wantVTop, st.wantVBot)
				}
			}
		})
	}
}

func TestScrolloffTinyViewportClamping(t *testing.T) {
	const total = 20
	for _, tc := range []struct {
		vis, scrolloff, wantPad int
	}{
		{1, 3, 0},
		{2, 3, 0},
		{3, 3, 1},
		{4, 3, 1},
		{5, 3, 2},
		{6, 3, 2},
		{6, 99, 2},
	} {
		t.Run("vis_"+string(rune('0'+tc.vis)), func(t *testing.T) {
			if got := EffectiveScrolloff(tc.vis, tc.scrolloff); got != tc.wantPad {
				t.Fatalf("EffectiveScrolloff(%d,%d) = %d, want %d", tc.vis, tc.scrolloff, got, tc.wantPad)
			}
			var l List
			l.SetScrolloff(tc.scrolloff)

			// Walk top -> bottom -> top; verify cursor is always visible, reaches 0 and total-1,
			// and re-settling at the same cursor never oscillates l.Top().
			for cur := 0; cur < total; cur++ {
				l.Select(cur, total)
				l.Settle(total, tc.vis)
				top1 := l.Top()
				l.Settle(total, tc.vis)
				if l.Top() != top1 {
					t.Fatalf("vis=%d cur=%d oscillated on re-settle: %d -> %d", tc.vis, cur, top1, l.Top())
				}
				vt, vb := l.ViewRange(total)
				if cur < vt || cur > vb {
					t.Fatalf("vis=%d cur=%d outside ViewRange [%d,%d]", tc.vis, cur, vt, vb)
				}
			}
			if l.At(total) != total-1 || l.Top() != total-tc.vis {
				t.Fatalf("vis=%d bottom edge: at=%d top=%d, want at=%d top=%d", tc.vis, l.At(total), l.Top(), total-1, total-tc.vis)
			}

			for cur := total - 1; cur >= 0; cur-- {
				l.Select(cur, total)
				l.Settle(total, tc.vis)
				top1 := l.Top()
				l.Settle(total, tc.vis)
				if l.Top() != top1 {
					t.Fatalf("vis=%d upward cur=%d oscillated on re-settle: %d -> %d", tc.vis, cur, top1, l.Top())
				}
				vt, vb := l.ViewRange(total)
				if cur < vt || cur > vb {
					t.Fatalf("vis=%d upward cur=%d outside ViewRange [%d,%d]", tc.vis, cur, vt, vb)
				}
			}
			if l.At(total) != 0 || l.Top() != 0 {
				t.Fatalf("vis=%d top edge: at=%d top=%d, want 0, 0", tc.vis, l.At(total), l.Top())
			}
		})
	}
}

func TestScrolloffVariableHeightsAndResetPreservesScrolloff(t *testing.T) {
	// Tasks-outliner style heights: first visible row takes 1 line, subsequent rows take 2 lines.
	// In 15 lines, 8 rows fit: 1 + 7*2 = 15. With scrolloff=3:
	// - moving down holds top=0 through cursor=4 (rows 5,6,7 visible below)
	// - cursor=5 advances top=1 (visible [1..8], 3 rows below)
	// - at bottom (29), top=22 (visible [22..29])
	// - reversing up holds top=22 through cursor=25, then cursor=24 pulls top=21.
	const n, lines = 30, 15
	spacerH := func(_ int, first bool) int {
		if first {
			return 1
		}
		return 2
	}

	var l List
	l.SetScrolloff(3)
	for cur := 0; cur <= 4; cur++ {
		l.Select(cur, n)
		l.ScrollHeights(n, lines, spacerH)
		if l.Top() != 0 {
			t.Fatalf("down cur=%d top=%d, want 0", cur, l.Top())
		}
	}
	l.Select(5, n)
	l.ScrollHeights(n, lines, spacerH)
	if vt, vb := l.ViewRange(n); l.Top() != 1 || vt != 1 || vb != 8 {
		t.Fatalf("down cur=5 top=%d view=[%d,%d], want 1 [1,8]", l.Top(), vt, vb)
	}

	l.Select(29, n)
	l.ScrollHeights(n, lines, spacerH)
	if vt, vb := l.ViewRange(n); l.Top() != 22 || vt != 22 || vb != 29 {
		t.Fatalf("bottom cur=29 top=%d view=[%d,%d], want 22 [22,29]", l.Top(), vt, vb)
	}
	for cur := 28; cur >= 25; cur-- {
		l.Select(cur, n)
		l.ScrollHeights(n, lines, spacerH)
		if l.Top() != 22 {
			t.Fatalf("reverse up cur=%d moved top to %d, want stationary 22", cur, l.Top())
		}
	}
	l.Select(24, n)
	l.ScrollHeights(n, lines, spacerH)
	if vt, vb := l.ViewRange(n); l.Top() != 21 || vt != 21 || vb != 28 {
		t.Fatalf("up past margin cur=24 top=%d view=[%d,%d], want 21 [21,28]", l.Top(), vt, vb)
	}

	// Uniform tall cards (4 lines each in 12 lines -> 3 fit): effective margin shrinks to 1 with zero oscillation.
	tall := func(int, bool) int { return 4 }
	var cards List
	cards.SettleHeightsWithScrolloff(10, 12, 3, tall)
	for cur := 0; cur < 10; cur++ {
		cards.Select(cur, 10)
		cards.SettleHeights(10, 12, tall)
		top1 := cards.Top()
		cards.SettleHeights(10, 12, tall)
		if cards.Top() != top1 {
			t.Fatalf("tall cards cur=%d oscillated %d -> %d", cur, top1, cards.Top())
		}
		vt, vb := cards.ViewRange(10)
		if cur < vt || cur > vb {
			t.Fatalf("tall cards cur=%d outside [%d,%d]", cur, vt, vb)
		}
	}

	// Reset keeps the configured scrolloff while zeroing cursor/top/viewEnd.
	l.Reset()
	if l.Scrolloff() != 3 || l.Top() != 0 || l.At(n) != 0 {
		t.Fatalf("after Reset: scrolloff=%d top=%d at=%d, want 3, 0, 0", l.Scrolloff(), l.Top(), l.At(n))
	}
}

func TestScrollPastEndFixedAndVariableHeights(t *testing.T) {
	// MaxTopPastEnd stops right before the last item crosses scrolloff from the top.
	if got := MaxTopPastEnd(30, 10, 3); got != 26 {
		t.Fatalf("MaxTopPastEnd(30, 10, 3) = %d, want 26", got)
	}
	if got := MaxTopPastEnd(30, 10, 0); got != 29 {
		t.Fatalf("MaxTopPastEnd(30, 10, 0) = %d, want 29", got)
	}
	if got := MaxTopPastEnd(2, 10, 3); got != 0 {
		t.Fatalf("MaxTopPastEnd(2, 10, 3) = %d, want 0", got)
	}

	// Fixed-height list with ScrollPastEnd=true advances top past total-visible as cursor reaches end.
	var l List
	l.SetScrolloff(3)
	l.SetScrollPastEnd(true)
	for _, tc := range []struct{ cur, wantTop int }{
		{26, 20},
		{27, 21},
		{28, 22},
		{29, 23},
	} {
		l.Select(tc.cur, 30)
		l.Settle(30, 10)
		if l.Top() != tc.wantTop {
			t.Fatalf("cur=%d: top=%d, want %d", tc.cur, l.Top(), tc.wantTop)
		}
	}
	// Pushing top past 23 (e.g., wheel scroll) is kept up to maxTop=26 and clamped there.
	if got := ClampTopPastEnd(26, 29, 30, 10, 3); got != 26 {
		t.Fatalf("ClampTopPastEnd at maxTop = %d, want 26", got)
	}
	if got := ClampTopPastEnd(29, 29, 30, 10, 3); got != 26 {
		t.Fatalf("ClampTopPastEnd past maxTop = %d, want 26", got)
	}
	// Reversing up from maxTop obeys scrolloff and reaches 0 cleanly.
	if got := ClampTopPastEnd(26, 28, 30, 10, 3); got != 25 {
		t.Fatalf("ClampTopPastEnd reverse k = %d, want 25", got)
	}
	for cur := 28; cur >= 0; cur-- {
		l.Select(cur, 30)
		l.Settle(30, 10)
	}
	if l.Top() != 0 {
		t.Fatalf("after reversing to 0: top=%d, want 0", l.Top())
	}

	// ClampTopOpt respects pastEnd flag.
	if got := ClampTopOpt(20, 29, 30, 10, 3, false); got != 20 {
		t.Fatalf("ClampTopOpt(pastEnd=false) = %d, want 20", got)
	}
	if got := ClampTopOpt(20, 29, 30, 10, 3, true); got != 23 {
		t.Fatalf("ClampTopOpt(pastEnd=true) = %d, want 23", got)
	}

	// Variable-height list with ScrollPastEnd=true keeps trailing space and never pushes last row out of view.
	spacerH := func(_ int, first bool) int {
		if first {
			return 1
		}
		return 2
	}
	var vl List
	vl.SetScrolloff(3)
	vl.SetScrollPastEnd(true)
	vl.Select(29, 30)
	vl.ScrollHeights(30, 15, spacerH)
	if vl.Top() <= 22 {
		t.Fatalf("variable ScrollPastEnd at last row: top=%d, want > 22", vl.Top())
	}
	if got := ClampVariableTopPastEnd(29, 29, 30, 15, 3, spacerH); got != 26 {
		t.Fatalf("ClampVariableTopPastEnd past maxTop = %d, want 26", got)
	}

	// Reset preserves both scrolloff and scrollPastEnd.
	vl.Reset()
	if !vl.ScrollPastEnd() || vl.Scrolloff() != 3 {
		t.Fatalf("after Reset: pastEnd=%v scrolloff=%d, want true, 3", vl.ScrollPastEnd(), vl.Scrolloff())
	}
}

func TestScrollPastGoesOnOnlyFromTheLastRow(t *testing.T) {
	for _, c := range []struct {
		on       bool
		at, want int
	}{{true, 29, 26}, {true, 28, 22}, {false, 29, 20}} {
		var l List
		l.SetScrolloff(3)
		l.SetScrollPastEnd(c.on)
		l.Select(c.at, 30)
		l.Settle(30, 10)
		l.ScrollPast(50, 30)
		l.Settle(30, 10)
		if l.Top() != c.want {
			t.Errorf("on %v, row %d: top %d, want %d", c.on, c.at, l.Top(), c.want)
		}
	}
}

func TestRemovalKeepsPastEndViewport(t *testing.T) {
	for _, variable := range []bool{false, true} {
		var l List
		l.SetScrollPastEnd(true)
		settle := func(n int) {
			if variable {
				l.SettleHeights(n, 10, nil)
			} else {
				l.Settle(n, 10)
			}
		}
		l.Select(29, 30)
		settle(30)
		l.ScrollPast(5, 30)
		settle(30)
		top := l.Top()
		settle(29)
		if top != 25 || l.Top() != top || l.At(29) != 28 {
			t.Fatalf("variable=%t: from top %d to %d, cursor %d", variable, top, l.Top(), l.At(29))
		}
	}
}
