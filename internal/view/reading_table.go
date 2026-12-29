package view

import (
	"encoding/csv"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/render"
)

const narrowestColumn = 8

// readTable is a CSV or TSV file as columns. When they do not all fit, even cut, each row is a
// list of its fields. It is false for a text that is no table.
func readTable(text, format string, w int) ([]textLine, bool) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	first, _, _ := strings.Cut(text, "\n")
	switch {
	case format == "tsv":
		r.Comma = '\t'
	case strings.Count(first, ";") > strings.Count(first, ","):
		r.Comma = ';'
	}
	all, err := r.ReadAll()
	if err != nil || len(all) == 0 {
		return nil, false
	}
	head, rows := all[0], all[1:]
	for _, row := range all {
		for c := range row {
			row[c] = oneLine(row[c])
		}
	}
	if lines, ok := wholeTable(head, rows, w); ok {
		return lines, true
	}
	if lines, ok := cutTable(head, rows, w); ok {
		return lines, true
	}
	return rowsAsFields(head, rows, w), true
}

func columnWidths(head []string, rows [][]string) []int {
	var widths []int
	for _, row := range append([][]string{head}, rows...) {
		for c, cell := range row {
			if c == len(widths) {
				widths = append(widths, 0)
			}
			widths[c] = max(widths[c], render.StringWidth(cell))
		}
	}
	return widths
}

// numbersW is the room for the number of a row and the space after it.
func numbersW(rows [][]string) int { return len(strconv.Itoa(len(rows))) + 2 }

func tableW(widths []int, rows [][]string) int {
	sum := numbersW(rows) + 2*max(0, len(widths)-1)
	for _, cw := range widths {
		sum += cw
	}
	return sum
}

// wholeTable lays out a table when it fits with nothing cut.
func wholeTable(head []string, rows [][]string, w int) ([]textLine, bool) {
	widths := columnWidths(head, rows)
	if tableW(widths, rows) > w {
		return nil, false
	}
	return drawTable(head, rows, widths), true
}

// cutTable takes room from the widest columns until the table fits.
func cutTable(head []string, rows [][]string, w int) ([]textLine, bool) {
	widths := columnWidths(head, rows)
	for over := tableW(widths, rows) - w; over > 0; over-- {
		widest := 0
		for c := range widths {
			if widths[c] > widths[widest] {
				widest = c
			}
		}
		if widths[widest] <= narrowestColumn {
			return nil, false
		}
		widths[widest]--
	}
	return drawTable(head, rows, widths), true
}

func drawTable(head []string, rows [][]string, widths []int) []textLine {
	numeric := make([]bool, len(widths))
	for c := range widths {
		for _, row := range rows {
			if c >= len(row) || row[c] == "" {
				continue
			}
			if _, err := strconv.ParseFloat(row[c], 64); err != nil {
				numeric[c] = false
				break
			}
			numeric[c] = true
		}
	}
	numW := numbersW(rows)
	line := func(num string, row []string, look func(c int) string) textLine {
		spans := []inlineSpan{{text: padLeft(num, numW-2) + "  ", look: "muted"}}
		for c, cw := range widths {
			cell := ""
			if c < len(row) {
				cell = cutTo(row[c], cw)
			}
			if numeric[c] {
				cell = padLeft(cell, cw)
			} else if c < len(widths)-1 {
				cell = pad(cell, cw)
			}
			if c < len(widths)-1 {
				cell += "  "
			}
			spans = append(spans, inlineSpan{text: cell, look: look(c)})
		}
		return lineOf(spans...)
	}
	top := line("", head, func(int) string { return lookKey })
	top.bold = true
	out := []textLine{top}
	for i, row := range rows {
		out = append(out, line(strconv.Itoa(i+1), row, func(c int) string {
			if numeric[c] {
				return lookNumber
			}
			return ""
		}))
	}
	return out
}

func rowsAsFields(head []string, rows [][]string, w int) []textLine {
	all := jsonNode{kind: "list"}
	for _, row := range rows {
		n := jsonNode{kind: "object"}
		for c, cell := range row {
			key := strconv.Itoa(c + 1)
			if c < len(head) && head[c] != "" {
				key = head[c]
			}
			n.add(key, jsonNode{text: cell})
		}
		all.add("", n)
	}
	if len(rows) == 0 {
		all.add("", jsonNode{text: strings.Join(head, ", ")})
	}
	return all.list(0, w)
}
