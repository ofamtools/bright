package list

// Kept is the place in a list for the next run of Bright: the row by its ID, and its number for
// when the row is gone.
type Kept struct {
	ID  string `json:"id,omitempty"`
	At  int    `json:"at,omitempty"`
	Top int    `json:"top,omitempty"`
}

// Keep is the place of the cursor in a list of n rows. id may be nil for rows without one.
func (l List) Keep(n int, id func(row int) string) Kept {
	out := Kept{At: l.cursor, Top: l.top}
	if n > 0 {
		out.At = l.At(n)
		if id != nil {
			out.ID = id(out.At)
		}
	}
	return out
}

// Return goes to a kept place in a list of n rows: to the row itself wherever it is now, else to
// the row at that number. The row stays at the same height of the screen.
func (l *List) Return(to Kept, n int, id func(row int) string) {
	at := max(0, to.At)
	if to.ID != "" && id != nil && (at >= n || id(at) != to.ID) {
		for i := range n {
			if id(i) == to.ID {
				at = i
				break
			}
		}
	}
	l.cursor, l.top, l.viewEnd = at, max(0, max(0, to.Top)+at-max(0, to.At)), 0
	if n > 0 {
		l.cursor, l.top = clamp(at, n), clamp(l.top, n)
	}
}
