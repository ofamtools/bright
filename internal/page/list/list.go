// Package list is the cursor and scroll position of one list of rows.
package list

// DefaultScrolloff is the default Vim-style scrolloff margin (rows kept ahead of
// the cursor toward the leading viewport border before scrolling begins).
const DefaultScrolloff = 3

// List does not keep the rows or their count, which can change under it, so callers pass
// the count. The zero value is at the first row with scrolloff 0 and scrollPastEnd false.
type List struct {
	cursor, top, viewEnd, scrolloff int
	scrollPastEnd                   bool
	fitRows, fitLines               int // the rows and the room at the last settle
}

// Reset goes back to the first row while keeping the configured scrolloff and scrollPastEnd.
func (l *List) Reset() { l.cursor, l.top, l.viewEnd = 0, 0, 0 }

// SetScrolloff sets the Vim-style scrolloff margin (clamped >= 0; 0 opts out).
func (l *List) SetScrolloff(n int) { l.scrolloff = max(0, n) }

// Scrolloff returns the configured scrolloff margin.
func (l List) Scrolloff() int { return l.scrolloff }

// SetScrollPastEnd enables or disables scrolling past the last row up to scrolloff.
func (l *List) SetScrollPastEnd(on bool) { l.scrollPastEnd = on }

// ScrollPastEnd reports whether scrolling past the last row is enabled.
func (l List) ScrollPastEnd() bool { return l.scrollPastEnd }

// ScrollPast is for the wheel: with the cursor on the last row, the view goes on by delta rows. The
// next Settle stops it at the scrolloff margin.
func (l *List) ScrollPast(delta, n int) {
	if l.scrollPastEnd && delta > 0 && n > 0 && l.At(n) == n-1 {
		l.top += delta
	}
}

// Select moves the cursor to row i of n, or the nearest one.
func (l *List) Select(i, n int) { l.cursor = clamp(i, n) }

// SelectTop is Select with the row at the top of the space, as far as the end of the list and
// the scrolloff allow it.
func (l *List) SelectTop(i, n int) {
	l.Select(i, n)
	l.top = l.cursor
}

// Move moves the cursor by delta rows.
func (l *List) Move(delta, n int) { l.Select(l.cursor+delta, n) }

// WrapMove moves the cursor by delta rows, wrapping around [0, n-1].
func (l *List) WrapMove(delta, n int) {
	if n <= 0 {
		l.cursor = 0
		return
	}
	cur := clamp(l.cursor, n)
	l.cursor = ((cur+delta)%n + n) % n
}

// At is the cursor's row in a list of n.
func (l List) At(n int) int { return clamp(l.cursor, n) }

// Top is the first visible row.
func (l List) Top() int { return l.top }

// ViewRange returns the inclusive [top, bottom] row indices visible in the current viewport.
func (l List) ViewRange(n int) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	top := clamp(l.top, n)
	end := l.viewEnd
	if end <= top || end > n {
		end = n
	}
	return top, end - 1
}

// EffectiveScrolloff clamps scrolloff to [0, (visible-1)/2] so tiny viewports
// (visible <= 2*scrolloff) keep a stable middle row without oscillation.
func EffectiveScrolloff(visible, scrolloff int) int {
	if scrolloff <= 0 || visible <= 2 {
		return 0
	}
	return min(scrolloff, (visible-1)/2)
}

// ClampTop computes the next top visible row for a fixed-height viewport using
// Vim scrolloff semantics: the cursor moves freely across the viewport without
// scrolling until its distance to the leading border reaches scrolloff, never
// hugging the opposite border on reversal, and cleanly reaching true dataset
// edges (index 0 and total-1).
func ClampTop(top, cursor, total, visible, scrolloff int) int {
	if total <= 0 {
		return 0
	}
	vis := max(1, visible)
	cur := clamp(cursor, total)
	maxTop := max(0, total-vis)
	top = max(0, min(top, maxTop))

	pad := EffectiveScrolloff(vis, scrolloff)
	if cur < top+pad {
		top = cur - pad
	} else if cur >= top+vis-pad {
		top = cur - vis + 1 + pad
	}
	return max(0, min(top, maxTop))
}

// MaxTopPastEnd returns the furthest allowed top index when scrolling past the end,
// stopping right before the last item would cross the scrolloff boundary or leave view.
func MaxTopPastEnd(total, visible, scrolloff int) int {
	if total <= 0 {
		return 0
	}
	return max(0, total-1-EffectiveScrolloff(max(1, visible), scrolloff))
}

// ClampTopPastEnd computes the next top visible row for a fixed-height viewport while
// allowing scrolling past the last row until only scrolloff rows remain above the last row.
func ClampTopPastEnd(top, cursor, total, visible, scrolloff int) int {
	if total <= 0 {
		return 0
	}
	vis := max(1, visible)
	cur := clamp(cursor, total)
	pad := EffectiveScrolloff(vis, scrolloff)
	maxTop := max(0, total-1-pad)
	top = max(0, min(top, maxTop))

	if cur < top+pad {
		top = cur - pad
	} else if cur >= top+vis-pad {
		top = cur - vis + 1 + pad
	}
	return max(0, min(top, maxTop))
}

// ClampTopOpt dispatches to ClampTopPastEnd when pastEnd is true, or ClampTop otherwise.
func ClampTopOpt(top, cursor, total, visible, scrolloff int, pastEnd bool) int {
	if pastEnd {
		return ClampTopPastEnd(top, cursor, total, visible, scrolloff)
	}
	return ClampTop(top, cursor, total, visible, scrolloff)
}

// ClampVariableTop computes the next top visible row for a variable-height list
// using Vim scrolloff semantics. Effective scrolloff shrinks automatically when
// tall rows or tiny viewports cannot fit symmetric margins around cursor.
func ClampVariableTop(top, cursor, total, lines, scrolloff int, height func(row int, first bool) int) int {
	return clampVariableTop(top, cursor, total, lines, scrolloff, false, height)
}

// ClampVariableTopPastEnd computes the next top visible row for a variable-height list
// while allowing scrolling past the last row up to the effective scrolloff boundary.
func ClampVariableTopPastEnd(top, cursor, total, lines, scrolloff int, height func(row int, first bool) int) int {
	return clampVariableTop(top, cursor, total, lines, scrolloff, true, height)
}

func clampVariableTop(top, cursor, total, lines, scrolloff int, pastEnd bool, height func(row int, first bool) int) int {
	if total <= 0 {
		return 0
	}
	at := clamp(cursor, total)
	lines = max(1, lines)
	top = clamp(top, total)

	rowH := func(row int, first bool) int {
		if height == nil {
			return 1
		}
		return max(1, height(row, first))
	}
	fitsWithin := func(from, to, limit int) bool {
		used := 0
		for r := from; r <= to; r++ {
			used += rowH(r, r == from)
			if used > limit {
				return false
			}
		}
		return true
	}

	pad := EffectiveScrolloff(lines, scrolloff)
	for pad > 0 && !fitsWithin(max(0, at-pad), min(total-1, at+pad), lines) {
		pad--
	}

	maxTop := total - 1
	if pastEnd {
		endPad := EffectiveScrolloff(lines, scrolloff)
		for endPad > 0 && !fitsWithin(max(0, total-1-endPad), total-1, lines) {
			endPad--
		}
		maxTop = max(0, total-1-endPad)
		top = min(top, maxTop)
	}

	if wantTop := max(0, at-pad); top > wantTop {
		top = wantTop
	}

	targetEnd := min(total-1, at+pad)
	budget := lines
	if pastEnd {
		budget = max(1, lines-max(0, at+pad-(total-1)))
	}
	used := 0
	for r := top; r <= targetEnd; r++ {
		used += rowH(r, r == top)
	}
	for top < at && used > budget {
		next := top + 1
		used += rowH(next, true) - rowH(next, false) - rowH(top, true)
		top = next
	}

	if pastEnd {
		return max(0, min(top, maxTop))
	}
	for top > 0 && fitsWithin(top-1, total-1, lines) {
		top--
	}
	return top
}

// refits says that the rows or the room changed since the last settle. Rows that fit now are then not left
// out of sight above, also when the list was scrolled past its end.
func (l *List) refits(n, lines int) bool {
	was := [2]int{l.fitRows, l.fitLines}
	l.fitRows, l.fitLines = n, lines
	return l.scrollPastEnd && was != [2]int{n, lines}
}

// Settle fits the list to n rows with room for visible, and keeps the cursor in view
// (respecting the configured scrolloff and scrollPastEnd settings).
// An empty list keeps its position for when rows return.
func (l *List) Settle(n, visible int) {
	if n <= 0 {
		l.viewEnd = 0
		return
	}
	vis := max(1, visible)
	l.Select(l.cursor, n)
	if l.refits(n, vis) {
		l.top = ClampTop(l.top, l.cursor, n, vis, l.scrolloff)
	}
	l.top = ClampTopOpt(l.top, l.cursor, n, vis, l.scrolloff, l.scrollPastEnd)
	l.viewEnd = min(n, l.top+vis)
}

// SettleWithScrolloff updates scrolloff and settles the fixed-height list.
func (l *List) SettleWithScrolloff(n, visible, scrolloff int) {
	l.SetScrolloff(scrolloff)
	l.Settle(n, visible)
}

// SettleHeights is Settle for rows of different heights: lines is the space, and height gives
// the lines of a row, which can depend on whether it is the first visible one.
func (l *List) SettleHeights(n, lines int, height func(row int, first bool) int) {
	if n > 0 {
		l.Select(l.cursor, n)
		l.ScrollHeights(n, lines, height)
	} else {
		l.viewEnd = 0
	}
}

// SettleHeightsWithScrolloff updates scrolloff and settles the variable-height list.
func (l *List) SettleHeightsWithScrolloff(n, lines, scrolloff int, height func(row int, first bool) int) {
	l.SetScrolloff(scrolloff)
	l.SettleHeights(n, lines, height)
}

// ScrollHeights is SettleHeights without moving the cursor: when a list gets shorter and then
// grows back, the cursor is on its old row again.
func (l *List) ScrollHeights(n, lines int, height func(row int, first bool) int) {
	if n <= 0 {
		l.viewEnd = 0
		return
	}
	at := l.At(n)
	if l.refits(n, lines) {
		l.top = ClampVariableTop(l.top, at, n, lines, l.scrolloff, height)
	}
	l.top = clampVariableTop(l.top, at, n, lines, l.scrolloff, l.scrollPastEnd, height)
	// Compute inclusive visible end from l.top within lines (always including at least l.top).
	visUsed := 0
	end := l.top
	for row := l.top; row < n; row++ {
		h := 1
		if height != nil {
			h = max(1, height(row, row == l.top))
		}
		if row > l.top && visUsed+h > lines {
			break
		}
		visUsed += h
		end = row + 1
	}
	l.viewEnd = max(l.top+1, min(n, end))
}

// ScrollHeightsWithScrolloff updates scrolloff and scrolls the variable-height list
// without modifying the stored cursor index.
func (l *List) ScrollHeightsWithScrolloff(n, lines, scrolloff int, height func(row int, first bool) int) {
	l.SetScrolloff(scrolloff)
	l.ScrollHeights(n, lines, height)
}

// JumpRootIndex steps from cur across indices where isRoot(i) is true by delta steps
// (positive = forward, negative = backward), clamping at the first/last root found.
func JumpRootIndex(cur, n, delta int, isRoot func(i int) bool) int {
	if n <= 0 || delta == 0 || isRoot == nil {
		return clamp(cur, n)
	}
	pos := clamp(cur, n)
	step := 1
	if delta < 0 {
		step = -1
		delta = -delta
	}
	for remaining := delta; remaining > 0; remaining-- {
		found := -1
		for i := pos + step; i >= 0 && i < n; i += step {
			if isRoot(i) {
				found = i
				break
			}
		}
		if found < 0 {
			break
		}
		pos = found
	}
	return pos
}

func clamp(i, n int) int { return max(0, min(i, n-1)) }
