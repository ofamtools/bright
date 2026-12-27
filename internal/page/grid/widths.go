// Package grid is the table of cells that the Data page and the editor share: how wide the
// columns are, which of them are in view, and how a header and a row look. What is in the cells
// is up to the page.
package grid

import (
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	MinWidth   = 8  // of any column
	EvenWidth  = 10 // from which columns share the width evenly
	PlainWidth = 18
	Step       = 8 // that one key makes a column wider or narrower
)

// The scopes say what the focus is on.
const (
	Cell   = "cell"
	Row    = "row"
	Column = "column"
)

// NextScope is the scope after this one.
func NextScope(scope string) string {
	switch scope {
	case Cell:
		return Row
	case Row:
		return Column
	}
	return Cell
}

// ScopeLabel is the scope on a badge.
func ScopeLabel(scope string) string {
	if scope == Column {
		return "COL"
	}
	return strings.ToUpper(scope)
}

// Fit says how wide the columns want to be.
type Fit struct {
	Body       int  // the cells in all
	Even       bool // columns share the width when there is room for all of them
	AutoExpand bool // content-aware sizing & auto-expand focused column when truncated
	FocusCol   int  // focused column index (used when HasFocus is true)
	HasFocus   bool // whether FocusCol is active
	Plain      func(col int) int
	Chosen     func(col int) int // the width that somebody gave it, or 0
	Wide       func(col int) bool
	Content    func(col int) int // the width that it needs, for a wide one
}

// Widths are the widths of n columns, each with one cell of space at its end.
func (f Fit) Widths(n int) []int {
	if n == 0 {
		return nil
	}
	body := max(f.Body, MinWidth)
	out := make([]int, n)
	touched := false
	for i := range out {
		touched = touched || f.Wide(i) || f.Chosen(i) > 0
	}
	even := body / n
	if !touched && f.Even && (even >= EvenWidth || n <= 6 && even >= MinWidth) {
		if f.AutoExpand && f.Content != nil {
			return f.fitContentBalanced(n, body, even)
		}
		for i := range out {
			out[i] = even
		}
		return out
	}
	for i := range out {
		w := min(body, f.Plain(i))
		if f.Even && even >= EvenWidth {
			w = even
		}
		if f.AutoExpand && f.HasFocus && i == f.FocusCol && f.Content != nil && f.Chosen(i) == 0 && !f.Wide(i) {
			need := f.Content(i)
			capW := max(w, min(body, max(body/2, 42)))
			if need > w {
				w = min(need, capW)
			}
		}
		if chosen := f.Chosen(i); chosen > 0 {
			w = Clamp(chosen, MinWidth, body)
		}
		if f.Wide(i) {
			w = Clamp(max(f.Content(i), min(body, max(w+14, 28))), EvenWidth, body)
		}
		out[i] = Clamp(w, MinWidth, body)
	}
	return out
}

// fitContentBalanced starts from balanced widths, reclaims unused slack from
// compact columns (such as bools/short IDs), and allocates it to columns whose
// values would otherwise be truncated — prioritizing FocusCol when space is tight.
func (f Fit) fitContentBalanced(n, body, even int) []int {
	out := make([]int, n)
	want := make([]int, n)
	totalWant := 0
	for i := range out {
		want[i] = Clamp(f.Content(i), MinWidth, body)
		totalWant += want[i]
	}
	// If all columns fit at full content width, give every column what it needs
	// and distribute remaining slack evenly so nothing truncates.
	if totalWant <= body {
		slack := body - totalWant
		add := slack / n
		rem := slack % n
		for i := range out {
			w := want[i] + add
			if i < rem {
				w++
			}
			out[i] = Clamp(w, MinWidth, body)
		}
		return out
	}

	// Otherwise, reclaim slack from columns shorter than `even` and give it
	// to columns that need more room, prioritizing FocusCol first.
	slack := 0
	for i := range out {
		if want[i] < even {
			out[i] = max(MinWidth, want[i])
			slack += even - out[i]
		} else {
			out[i] = even
		}
	}
	slack += body - even*n

	give := func(i int) {
		if slack <= 0 {
			return
		}
		need := want[i] - out[i]
		if need <= 0 {
			return
		}
		take := min(need, slack)
		out[i] += take
		slack -= take
	}
	if f.HasFocus && f.FocusCol >= 0 && f.FocusCol < n {
		give(f.FocusCol)
	}
	for i := range out {
		if f.HasFocus && i == f.FocusCol {
			continue
		}
		give(i)
	}
	// If focused column is still truncated and narrow, let it expand up to a
	// readable cap (scrolling horizontally cleanly if needed).
	if f.HasFocus && f.FocusCol >= 0 && f.FocusCol < n && want[f.FocusCol] > out[f.FocusCol] {
		capW := max(out[f.FocusCol], min(body, max(body/2, 42)))
		out[f.FocusCol] = min(want[f.FocusCol], capW)
	}
	return out
}

// Offset is the first column to show so that col is in view, with no empty space on the right
// that columns on the left could fill.
func Offset(widths []int, body, col, offset int) int {
	n := len(widths)
	if n == 0 {
		return 0
	}
	col = Clamp(col, 0, n-1)
	offset = Clamp(offset, 0, col)
	sum := func(from, to int) (used int) {
		for _, w := range widths[from:to] {
			used += w
		}
		return used
	}
	for offset < col && sum(offset, col+1) > body {
		offset++
	}
	for offset > 0 && sum(offset-1, n) <= body {
		offset--
	}
	return offset
}

// View is the columns in view, with the widths that they have there.
type View struct {
	Cols, Widths []int
	Left, Right  bool // there are more on that side
}

// Visible is the view that starts with column start. The last one is cut off if a part of it
// fits.
func Visible(widths []int, body, start int) View {
	n := len(widths)
	if n == 0 || body <= 0 {
		return View{}
	}
	start = Clamp(start, 0, n-1)
	v := View{Left: start > 0}
	rest := body
	for i := start; i < n; i++ {
		w := widths[i]
		if w > rest && len(v.Cols) > 0 {
			v.Right = true
			if rest >= MinWidth {
				v.Cols, v.Widths = append(v.Cols, i), append(v.Widths, rest)
			}
			return v
		}
		w = min(w, body)
		v.Cols, v.Widths = append(v.Cols, i), append(v.Widths, w)
		rest -= w
	}
	return v
}

// OneLine is a text for a cell, with a sign for each line end.
func OneLine(text string) string {
	return strings.NewReplacer("\r\n", " ↵ ", "\r", " ↵ ", "\n", " ↵ ", "\t", " ").Replace(text)
}

// Wrap breaks a text into lines of w cells, and leaves out what is after the last one of them.
func Wrap(text string, w, lines int) []string {
	if w <= 0 || lines <= 0 {
		return nil
	}
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "  ").Replace(text)
	if text == "" {
		return []string{"(empty)"}
	}
	var out []string
	raw := strings.Split(text, "\n")
	for _, line := range raw {
		for {
			part := take(line, w)
			out = append(out, part)
			line = line[len(part):]
			if line == "" || len(out) == lines {
				break
			}
		}
		if len(out) == lines {
			if line != "" || len(raw) > 1 {
				if w > 1 {
					out[lines-1] = runewidth.Truncate(out[lines-1], w-1, "") + "…"
				}
			}
			break
		}
	}
	return out
}

func take(s string, w int) string {
	used := 0
	for i, r := range s {
		used += max(0, runewidth.RuneWidth(r))
		if used > w {
			if i == 0 {
				return string(r) // at least one, so that it comes to an end
			}
			return s[:i]
		}
	}
	return s
}

// Clamp is v, but not below lo and not above hi.
func Clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
