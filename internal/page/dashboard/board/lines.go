package board

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
)

const titleLines = 3

// Lines are the texts of a row, broken to the width, with a free line above each heading.
func Lines(row Row, w int) []Line {
	var out []Line
	for _, text := range row.Body {
		if text.Head && len(out) > 0 {
			out = append(out, Line{})
		}
		for _, line := range wrap(text.Text, w) {
			out = append(out, Line{Text: line, Tone: text.Tone, Head: text.Head})
		}
	}
	return out
}

// Title is the start of a long title, broken to the width.
func Title(text string, w int) []string {
	lines := wrap(text, w)
	if len(lines) > titleLines {
		lines = append(lines[:titleLines-1:titleLines-1], lines[titleLines-1]+"…")
	}
	return lines
}

func wrap(text string, w int) []string {
	var out []string
	for para := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		lines, _, _ := render.WrapCells(strings.TrimRight(para, "\r\t "), 0, max(1, w))
		out = append(out, lines...)
	}
	return out
}
