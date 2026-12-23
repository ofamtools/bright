// Package list is the cursor and scroll position of one list of rows.
package list

// List does not keep the rows or their count, which can change under it, so callers pass
// the count. The zero value is at the first row.
type List struct{ cursor, top int }

// Reset goes back to the first row.
func (l *List) Reset() { *l = List{} }

// Select moves the cursor to row i of n, or the nearest one.
func (l *List) Select(i, n int) { l.cursor = clamp(i, n) }

// Move moves the cursor by delta rows.
func (l *List) Move(delta, n int) { l.Select(l.cursor+delta, n) }

// At is the cursor's row in a list of n.
func (l List) At(n int) int { return clamp(l.cursor, n) }

// Top is the first visible row.
func (l List) Top() int { return l.top }

// Settle fits the list to n rows with room for visible, and keeps the cursor in view
// without blank space at the end. An empty list keeps its position for when rows return.
func (l *List) Settle(n, visible int) {
	if n <= 0 {
		return
	}
	l.Select(l.cursor, n)
	l.top = max(l.top, l.cursor-visible+1)
	l.top = max(0, min(l.top, l.cursor, n-visible))
}

// SettleHeights is Settle for rows of different heights: lines is the space, and height gives
// the lines of a row, which can depend on whether it is the first visible one.
func (l *List) SettleHeights(n, lines int, height func(row int, first bool) int) {
	if n > 0 {
		l.Select(l.cursor, n)
		l.ScrollHeights(n, lines, height)
	}
}

// ScrollHeights is SettleHeights without moving the cursor: when a list gets shorter and then
// grows back, the cursor is on its old row again.
func (l *List) ScrollHeights(n, lines int, height func(row int, first bool) int) {
	if n <= 0 {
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
}

func clamp(i, n int) int { return max(0, min(i, n-1)) }
