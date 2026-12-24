// Package list is the cursor and scroll position of one list of rows.
package list

// List does not keep the rows or their count, which can change under it, so callers pass
// the count. The zero value is at the first row.
type List struct{ cursor, top, viewEnd int }

// Reset goes back to the first row.
func (l *List) Reset() { *l = List{} }

// Select moves the cursor to row i of n, or the nearest one.
func (l *List) Select(i, n int) { l.cursor = clamp(i, n) }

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

// Settle fits the list to n rows with room for visible, and keeps the cursor in view
// without blank space at the end. An empty list keeps its position for when rows return.
func (l *List) Settle(n, visible int) {
	if n <= 0 {
		l.viewEnd = 0
		return
	}
	vis := max(1, visible)
	l.Select(l.cursor, n)
	l.top = max(l.top, l.cursor-vis+1)
	l.top = max(0, min(l.top, l.cursor, n-vis))
	l.viewEnd = min(n, l.top+vis)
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

// ScrollHeights is SettleHeights without moving the cursor: when a list gets shorter and then
// grows back, the cursor is on its old row again.
func (l *List) ScrollHeights(n, lines int, height func(row int, first bool) int) {
	if n <= 0 {
		l.viewEnd = 0
		return
	}
	at := l.At(n)
	l.top = min(l.top, at)
	used := 0
	for row := l.top; row <= at; row++ {
		used += height(row, row == l.top)
	}
	for ; l.top < at && used > lines; l.top++ {
		next := l.top + 1
		used += height(next, true) - height(next, false) - height(l.top, true)
	}
	// Compute inclusive visible end from l.top within lines (always including at least l.top).
	visUsed := 0
	end := l.top
	for row := l.top; row < n; row++ {
		h := max(1, height(row, row == l.top))
		if row > l.top && visUsed+h > lines {
			break
		}
		visUsed += h
		end = row + 1
	}
	l.viewEnd = max(l.top+1, min(n, end))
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
