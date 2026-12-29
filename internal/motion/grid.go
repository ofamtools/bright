// Package motion computes where a motion lands. It knows no page and changes nothing.
package motion

// Grid is a cursor among size places, which stand in rows of cols places.
type Grid struct {
	at, size, rows, cols int
	top, bottom          int
	view                 bool
}

// NewGrid places the cursor inside the grid. rows is how many rows are in sight.
func NewGrid(at, size, rows, cols int) Grid {
	return Grid{at: Clamp(at, size), size: size, rows: rows, cols: max(1, cols)}
}

// WithView is the grid with the first and the last place that are in sight.
func (g Grid) WithView(top, bottom int) Grid {
	g.view = g.size > 0
	g.top = Clamp(top, g.size)
	g.bottom = max(g.top, Clamp(bottom, g.size))
	return g
}

func (g Grid) At() int { return g.at }

func (g Grid) rowStart() int { return g.at - g.at%g.cols }

func (g Grid) rowEnd() int { return min(g.size-1, g.rowStart()+g.cols-1) }

// AtRowEdge is whether no row follows in the direction of step: up is below 0, down is above.
func (g Grid) AtRowEdge(step int) bool {
	if g.size == 0 {
		return step != 0
	}
	row := g.at / g.cols
	return step < 0 && row == 0 || step > 0 && row >= (g.size-1)/g.cols
}

// AtColumnEdge is whether the row ends here in the direction of step: left is below 0.
func (g Grid) AtColumnEdge(step int) bool {
	if g.size == 0 {
		return step != 0
	}
	return step < 0 && g.at == g.rowStart() || step > 0 && g.at == g.rowEnd()
}

// Down is the place that many rows further down in the same column.
func (g Grid) Down(step int) int {
	return Clamp(g.at/g.cols+step, (g.size+g.cols-1)/g.cols)*g.cols + g.at%g.cols
}

// To is where the unit of a motion leads. It can lie outside of the grid; an unknown unit
// stays where it is.
func (g Grid) To(unit string, step int) int {
	switch unit {
	case "item", "row":
		return g.at + step
	case "column":
		return max(g.rowStart(), min(g.rowEnd(), g.at+step))
	case "first":
		return 0
	case "last":
		return g.size - 1
	case "start":
		return g.rowStart()
	case "end":
		return g.rowEnd()
	case "half":
		return g.at + step*max(1, g.rows/2)*g.cols
	case "screen":
		return g.at + step*g.rows*g.cols
	case "viewport_top":
		return g.top // without a view it is 0
	case "viewport_mid":
		if !g.view {
			return g.size / 2
		}
		return g.top + (g.bottom-g.top+1)/2
	case "viewport_bottom":
		if !g.view {
			return g.size - 1
		}
		return g.bottom
	}
	return g.at
}

// CaretKey is the key that moves a caret like the unit does, or "" if none does.
func CaretKey(unit string, step int, firstNonBlank bool) string {
	switch {
	case unit == "column" && step < 0:
		return "left"
	case unit == "column":
		return "right"
	case unit == "start" && firstNonBlank:
		return "^"
	case unit == "start":
		return "0"
	case unit == "end":
		return "$"
	}
	return ""
}

// Clamp is the place nearest to at among size places, and 0 if there is none.
func Clamp(at, size int) int { return max(0, min(at, size-1)) }
