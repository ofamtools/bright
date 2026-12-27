package structdoc

import (
	"cmp"
	"math/big"
	"path"
	"slices"
	"strings"
)

// Table is a CSV or TSV text with its cells. Row 0 is the first line, which mostly holds the
// names of the columns.
type Table struct {
	text  string
	comma byte
	eol   string
	rows  []tableRow
	width int
}

type tableRow struct {
	cells []tableCell
	span  Span // without the line end
	end   int  // with it
}

type tableCell struct {
	span  Span
	value string
}

// Separator is what stands between the cells: a tab in a .tsv, and in other files the one of
// comma, semicolon, tab and bar that the first line has most of.
func Separator(name, text string) byte {
	if strings.EqualFold(path.Ext(name), ".tsv") {
		return '\t'
	}
	counts, quoted := map[byte]int{}, false
	for i := 0; i < len(text) && (quoted || text[i] != '\n'); i++ {
		if text[i] == '"' {
			quoted = !quoted
		} else if !quoted {
			counts[text[i]]++
		}
	}
	best := byte(',')
	for _, c := range []byte(";\t|") {
		if counts[c] > counts[best] {
			best = c
		}
	}
	return best
}

// ParseTable reads the cells of a text. The error is a *SyntaxError.
func ParseTable(text string, comma byte) (*Table, error) {
	t := &Table{text: text, comma: comma, eol: "\n"}
	if i := strings.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		t.eol = "\r\n"
	}
	at := len(text) - len(strings.TrimPrefix(text, "\ufeff"))
	for at < len(text) {
		row := tableRow{span: Span{Start: at}}
		for {
			cell, next, err := t.cell(at)
			if err != nil {
				return nil, err
			}
			row.cells = append(row.cells, cell)
			if at = next; at < len(text) && text[at] == comma {
				at++
				continue
			}
			break
		}
		row.span.End = at
		if strings.HasPrefix(text[at:], "\r\n") {
			at += 2
		} else if at < len(text) {
			at++
		}
		row.end = at
		t.rows = append(t.rows, row)
		t.width = max(t.width, len(row.cells))
	}
	return t, nil
}

func (t *Table) cell(at int) (tableCell, int, error) {
	start := at
	if at < len(t.text) && t.text[at] == '"' {
		for at++; ; at++ {
			end := strings.IndexByte(t.text[at:], '"')
			if end < 0 {
				return tableCell{}, 0, broken(start, "the quote has no end")
			}
			if at += end + 1; at >= len(t.text) || t.text[at] != '"' {
				break
			}
		}
		value := strings.ReplaceAll(t.text[start+1:at-1], `""`, `"`)
		if at < len(t.text) && t.text[at] != t.comma && t.text[at] != '\n' && !strings.HasPrefix(t.text[at:], "\r\n") {
			return tableCell{}, 0, broken(at, "there is text after the quote")
		}
		return tableCell{Span{start, at}, value}, at, nil
	}
	for at < len(t.text) && t.text[at] != t.comma && t.text[at] != '\n' && !strings.HasPrefix(t.text[at:], "\r\n") {
		at++
	}
	return tableCell{Span{start, at}, t.text[start:at]}, at, nil
}

func (t *Table) Rows() int       { return len(t.rows) }
func (t *Table) Columns() int    { return t.width }
func (t *Table) Separator() byte { return t.comma }

// Cell is the text of a cell. A row can be shorter than the others; the rest of it is empty.
func (t *Table) Cell(row, col int) string {
	if row < 0 || row >= len(t.rows) || col < 0 || col >= len(t.rows[row].cells) {
		return ""
	}
	return t.rows[row].cells[col].value
}

// Offset is where a cell starts in the text.
func (t *Table) Offset(row, col int) int {
	if len(t.rows) == 0 {
		return 0
	}
	r := t.rows[max(0, min(row, len(t.rows)-1))]
	if col >= len(r.cells) {
		return r.span.End
	}
	return r.cells[max(0, col)].span.Start
}

// At is the cell at a byte of the text.
func (t *Table) At(offset int) (row, col int) {
	for i, r := range t.rows {
		if offset < r.end || i == len(t.rows)-1 {
			for k, c := range r.cells {
				if offset <= c.span.End {
					return i, k
				}
			}
			return i, len(r.cells) - 1
		}
	}
	return 0, 0
}

// quote writes a cell, in quotes if it needs them or if it had them.
func (t *Table) quote(value string, had bool) string {
	if had || strings.ContainsAny(value, "\"\r\n"+string(rune(t.comma))) || value != strings.TrimSpace(value) {
		return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
	}
	return value
}

// Set changes a cell. A row that is too short gets the cells up to it.
func (t *Table) Set(row, col int, value string) []Splice {
	if row < 0 || row >= len(t.rows) || col < 0 {
		return nil
	}
	r := t.rows[row]
	if col >= len(r.cells) {
		if value == "" {
			return nil
		}
		fill := strings.Repeat(string(rune(t.comma)), col-len(r.cells)+1)
		return []Splice{{r.span.End, r.span.End, fill + t.quote(value, false)}}
	}
	c := r.cells[col]
	if c.value == value {
		return nil
	}
	had := strings.HasPrefix(c.span.Of(t.text), `"`)
	return []Splice{{c.span.Start, c.span.End, t.quote(value, had)}}
}

func (t *Table) line(values []string) string {
	out := make([]string, max(1, t.width))
	for i := range out {
		if i < len(values) {
			out[i] = t.quote(values[i], false)
		}
	}
	if len(out) == 1 && out[0] == "" {
		return `""` // an empty line would be no row for some programs
	}
	return strings.Join(out, string(rune(t.comma)))
}

// Values are the cells of a row.
func (t *Table) Values(row int) []string {
	out := make([]string, t.width)
	for i := range out {
		out[i] = t.Cell(row, i)
	}
	return out
}

// InsertRow puts a row in so that it is the one with that index.
func (t *Table) InsertRow(index int, values []string) []Splice {
	line := t.line(values)
	if index < len(t.rows) {
		at := t.rows[max(0, index)].span.Start
		return []Splice{{at, at, line + t.eol}}
	}
	if len(t.rows) == 0 {
		return []Splice{{len(t.text), len(t.text), line + t.eol}}
	}
	last := t.rows[len(t.rows)-1]
	if last.end == last.span.End { // the file has no line end at its end, and keeps it so
		return []Splice{{last.end, last.end, t.eol + line}}
	}
	return []Splice{{last.end, last.end, line + t.eol}}
}

// RemoveRows takes out the rows from first to last.
func (t *Table) RemoveRows(first, last int) []Splice {
	first, last = max(0, min(first, last)), min(max(first, last), len(t.rows)-1)
	if first > last {
		return nil
	}
	start, end := t.rows[first].span.Start, t.rows[last].end
	if end == t.rows[last].span.End && first > 0 {
		start = t.rows[first-1].span.End
	}
	return []Splice{{Start: start, End: end}}
}

// arrange writes the rows from one on in another order. The line ends stay in their places.
func (t *Table) arrange(from int, order []int) []Splice {
	var out []Splice
	for i, row := range order {
		if row != from+i {
			at := t.rows[from+i].span
			out = append(out, Splice{at.Start, at.End, t.rows[row].span.Of(t.text)})
		}
	}
	return out
}

// MoveRow changes places with the rows up to step further, and says where the row is then.
func (t *Table) MoveRow(row, step, first int) ([]Splice, int) {
	to := max(first, min(row+step, len(t.rows)-1))
	if to == row || row < first {
		return nil, row
	}
	order := t.order(first)
	order = slices.Insert(slices.Delete(order, row-first, row-first+1), to-first, row)
	return t.arrange(first, order), to
}

func (t *Table) order(first int) []int {
	out := make([]int, len(t.rows)-first)
	for i := range out {
		out[i] = first + i
	}
	return out
}

// SortRows puts the rows from first on in the order of a column.
func (t *Table) SortRows(first, col int, down bool) []Splice {
	if first >= len(t.rows) {
		return nil
	}
	order := t.order(first)
	slices.SortStableFunc(order, func(a, b int) int {
		x, y := t.Cell(a, col), t.Cell(b, col)
		if x == "" || y == "" { // empty ones last, both ways
			return cmp.Compare(len(y), len(x))
		}
		if down {
			x, y = y, x
		}
		return Compare(x, y)
	})
	return t.arrange(first, order)
}

// InsertColumn puts a column in so that it is the one with that index, with name in row 0.
func (t *Table) InsertColumn(index int, name string) []Splice {
	index = max(0, min(index, t.width))
	sep := string(rune(t.comma))
	var out []Splice
	for i, r := range t.rows {
		value := ""
		if i == 0 {
			value = t.quote(name, false)
		}
		switch {
		case index < len(r.cells):
			at := r.cells[index].span.Start
			out = append(out, Splice{at, at, value + sep})
		case index == len(r.cells):
			out = append(out, Splice{r.span.End, r.span.End, sep + value})
		}
	}
	return out
}

// RemoveColumn takes a column out.
func (t *Table) RemoveColumn(col int) []Splice {
	var out []Splice
	for _, r := range t.rows {
		if col >= len(r.cells) {
			continue
		}
		at := r.cells[col].span
		if col+1 < len(r.cells) {
			at.End++
		} else if col > 0 {
			at.Start--
		}
		out = append(out, Splice{Start: at.Start, End: at.End})
	}
	return out
}

// MoveColumn changes places with the column that is step further, and says where it is then.
func (t *Table) MoveColumn(col, step int) ([]Splice, int) {
	to := max(0, min(col+step, t.width-1))
	if to == col {
		return nil, col
	}
	var out []Splice
	for _, r := range t.rows {
		cells := make([]string, t.width)
		for i, c := range r.cells {
			cells[i] = c.span.Of(t.text)
		}
		moved := cells[col]
		cells = slices.Insert(slices.Delete(cells, col, col+1), to, moved)
		out = append(out, Splice{r.span.Start, r.span.End, strings.Join(cells, string(rune(t.comma)))})
	}
	return out, to
}

// Compare puts numbers in the order of numbers, and before other text.
func Compare(a, b string) int {
	x, okX := new(big.Float).SetString(a)
	y, okY := new(big.Float).SetString(b)
	switch {
	case okX && okY:
		return x.Cmp(y)
	case okX:
		return -1
	case okY:
		return 1
	}
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}
