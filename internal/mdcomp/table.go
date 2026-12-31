package mdcomp

import (
	"strings"

	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	parse "ofam.dev/o-tui/markdown"
)

func visWidth(s string) int { return render.StringWidth(refpill.Unmarked(s)) }

func prepRow(row [][]Span, fn func(string) string, nat []int) [][]Span {
	out := make([][]Span, len(row))
	for c, cell := range row {
		cp := make([]Span, len(cell))
		for i, sp := range cell {
			if fn != nil && sp.Look != "code" && sp.Look != "link" {
				sp.Text = fn(sp.Text)
			}
			sp.Text = grid.OneLine(sp.Text)
			cp[i] = sp
		}
		out[c] = cp
		if c < len(nat) {
			nat[c] = max(nat[c], visWidth(parse.PlainText(cp)))
		}
	}
	return out
}

// renderTable lays out a Markdown Table using Mabuchii's grid.Fit column-width sizing,
// alignment, styled header + separator rule, alternating rows, and narrow-width fallback.
func renderTable(t Table, w int, transform func(string) string) []Line {
	numCols := len(t.Headers)
	for _, r := range t.Rows {
		numCols = max(numCols, len(r))
	}
	if numCols == 0 {
		return nil
	}
	nat := make([]int, numCols)
	for c := range nat {
		nat[c] = 1
	}
	var headers [][]Span
	if t.HasHeader {
		headers = prepRow(t.Headers, transform, nat)
	}
	rows := make([][][]Span, len(t.Rows))
	for r, row := range t.Rows {
		rows[r] = prepRow(row, transform, nat)
	}
	gap := 2
	if w < numCols*8 {
		gap = 1
	}
	totalNat := tableSum(nat, gap)
	if !t.HasHeader && len(rows) == 1 && totalNat > w {
		return renderInlineJoinedRow(rows[0], w)
	}
	if numCols > 1 && w < numCols*5+(numCols-1) {
		return renderStackedTable(headers, rows, t.HasHeader, w)
	}
	colW := fitTableColumns(nat, numCols, gap, w, totalNat)
	aligns := make([]Align, numCols)
	copy(aligns, t.Aligns)

	var out []Line
	if t.HasHeader {
		out = append(out, renderTableRow(headers, colW, aligns, gap, true, true, "amber")...)
		out = append(out, Line{Text: strings.Repeat("─", min(w, tableSum(colW, gap))), Tone: "border", CheckAt: -1})
	}
	for ri, row := range rows {
		out = append(out, renderTableRow(row, colW, aligns, gap, false, ri%2 == 1, "")...)
	}
	return out
}

func fitTableColumns(nat []int, numCols, gap, w, totalNat int) []int {
	if totalNat <= w {
		return nat
	}
	colGap := func(c int) int {
		if c < numCols-1 {
			return gap
		}
		return 0
	}
	need := func(c int) int { return nat[c] + colGap(c) }
	slots := grid.Fit{
		Body: w, Even: true, AutoExpand: true,
		Plain:   func(c int) int { return min(need(c), grid.PlainWidth) },
		Chosen:  func(int) int { return 0 },
		Wide:    func(int) bool { return false },
		Content: need,
	}.Widths(numCols)
	colW := make([]int, numCols)
	for c := range numCols {
		colW[c] = max(1, slots[c]-colGap(c))
	}
	slack := max(0, w-tableSum(colW, gap))
	for c := range numCols {
		if colW[c] > nat[c] {
			slack, colW[c] = slack+colW[c]-nat[c], nat[c]
		}
	}
	for grew := true; slack > 0 && grew; {
		grew = false
		for c := range numCols {
			if slack > 0 && colW[c] < nat[c] {
				colW[c], slack, grew = colW[c]+1, slack-1, true
			}
		}
	}
	for over := tableSum(colW, gap) - w; over > 0; over-- {
		widest := 0
		for c := range colW {
			if colW[c] > colW[widest] {
				widest = c
			}
		}
		if colW[widest] <= 1 {
			break
		}
		colW[widest]--
	}
	return colW
}

func tableSum(colW []int, gap int) int {
	sum := gap * max(0, len(colW)-1)
	for _, cw := range colW {
		sum += cw
	}
	return sum
}

func renderTableRow(row [][]Span, colW []int, aligns []Align, gap int, bold, raised bool, tone string) []Line {
	numCols := len(colW)
	wrapped, height := make([][][]Span, numCols), 1
	for c := range numCols {
		if c < len(row) {
			wrapped[c] = wrapCellSpans(row[c], colW[c])
		} else {
			wrapped[c] = [][]Span{nil}
		}
		height = max(height, len(wrapped[c]))
	}
	sep := strings.Repeat(" ", gap)
	out := make([]Line, 0, height)
	for r := range height {
		var spans []Span
		for c := range numCols {
			var part []Span
			if r < len(wrapped[c]) {
				part = wrapped[c][r]
			}
			spans = append(spans, alignSpans(part, colW[c], aligns[c], c < numCols-1)...)
			if c < numCols-1 {
				spans = append(spans, Span{Text: sep})
			}
		}
		out = append(out, Line{
			Text: strings.TrimRight(parse.PlainText(spans), " "), Tone: tone, Bold: bold, Raised: raised,
			Spans: spans, LinkURL: firstSpanURL(spans), CheckAt: -1, More: r > 0,
		})
	}
	return out
}

func wrapCellSpans(cell []Span, w int) [][]Span {
	plain := parse.PlainText(cell)
	if plain == "" {
		return [][]Span{nil}
	}
	var lines []string
	if w >= 8 {
		lines = render.Wrap(plain, w)
	} else {
		lines, _, _ = render.WrapCells(plain, 0, max(1, w))
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
		}
	}
	if len(lines) == 0 {
		return [][]Span{nil}
	}
	return parse.CarryPills(parse.SpreadSpans(cell, lines), refpill.Carry)
}

func alignSpans(spans []Span, w int, align Align, padRight bool) []Span {
	pad := max(0, w-visWidth(parse.PlainText(spans)))
	if pad == 0 {
		return spans
	}
	var left, right int
	switch align {
	case parse.AlignRight:
		left = pad
	case parse.AlignCenter:
		left, right = pad/2, pad-pad/2
	default:
		right = pad
	}
	out := make([]Span, 0, len(spans)+2)
	if left > 0 {
		out = append(out, Span{Text: strings.Repeat(" ", left)})
	}
	out = append(out, spans...)
	if padRight && right > 0 {
		out = append(out, Span{Text: strings.Repeat(" ", right)})
	}
	return out
}

func renderInlineJoinedRow(row [][]Span, w int) []Line {
	var joined []Span
	for c, cell := range row {
		if c > 0 {
			joined = append(joined, Span{Text: "  "})
		}
		joined = append(joined, cell...)
	}
	lines, _, _ := render.WrapCells(parse.PlainText(joined), 0, max(1, w))
	spread := parse.CarryPills(parse.SpreadSpans(joined, lines), refpill.Carry)
	out := make([]Line, len(spread))
	for i, sp := range spread {
		out[i] = Line{Text: parse.PlainText(sp), Spans: sp, LinkURL: firstSpanURL(sp), CheckAt: -1, More: i > 0}
	}
	return out
}

func renderStackedTable(headers [][]Span, rows [][][]Span, hasHeader bool, w int) []Line {
	var out []Line
	for ri, row := range rows {
		if ri > 0 {
			out = append(out, Line{Text: strings.Repeat("─", min(w, 12)), Tone: "border", CheckAt: -1})
		}
		for c, cell := range row {
			var combined []Span
			if hasHeader && c < len(headers) {
				if hdr := strings.TrimSpace(parse.PlainText(headers[c])); hdr != "" {
					combined = append(combined, Span{Text: hdr + ": ", Look: "amber"})
				}
			}
			combined = append(combined, cell...)
			for li, sp := range wrapCellSpans(combined, max(4, w)) {
				out = append(out, Line{Text: parse.PlainText(sp), Spans: sp, Raised: ri%2 == 1, LinkURL: firstSpanURL(sp), CheckAt: -1, More: li > 0})
			}
		}
	}
	return out
}

func firstSpanURL(spans []Span) string {
	for _, sp := range spans {
		if sp.URI != "" {
			return sp.URI
		}
	}
	return ""
}
