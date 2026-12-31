package board

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"

	"github.com/mattn/go-runewidth"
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

// Preview is what was asked last, on one line, and up to most lines of the answer. It is empty for
// a row that has neither.
func Preview(row Row, w, most int) []Line {
	var out []Line
	if most <= 0 || w < 4 {
		return nil
	}
	if row.Asked != "" {
		out = append(out, Line{Text: "› " + row.Asked, Tone: "violet"})
	}
	var said []string
	for para := range strings.SplitSeq(row.Said, "\n") {
		if para == "" {
			continue
		}
		if r := []rune(para); len(r) > w*(most+1) { // the rest never shows
			para = string(r[:w*(most+1)])
		}
		if said = append(said, wrap(para, w)...); len(said) > most {
			break
		}
	}
	if len(said) > most {
		said = said[:most]
		said[most-1] = strings.TrimRight(runewidth.Truncate(said[most-1], w-1, ""), " ") + "…"
	}
	for _, line := range said {
		out = append(out, Line{Text: line})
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
