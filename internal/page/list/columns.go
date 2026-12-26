package list

const columnGap = 2

// Column is one column of a list. One without a width takes what is left, and Need is the width
// of the list from which it is shown.
type Column struct {
	ID, Head string
	W, Need  int
	Right    bool
	X        int // set by FitColumns
}

// Columns are the columns that fit, each at its place.
type Columns []Column

// FitColumns places the columns side by side from x on.
func FitColumns(x, width int, cols []Column) Columns {
	var out Columns
	rest := width
	for _, c := range cols {
		if c.Need <= width {
			out = append(out, c)
			rest -= c.W + columnGap
		}
	}
	for i := range out {
		if out[i].W == 0 {
			out[i].W = max(8, rest+columnGap)
		}
		out[i].X = x
		x += out[i].W + columnGap
	}
	return out
}

// Of finds a column. One that is not shown has width 0.
func (cs Columns) Of(id string) Column {
	for _, c := range cs {
		if c.ID == id {
			return c
		}
	}
	return Column{}
}
