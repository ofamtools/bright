package tasks

import (
	"strings"

	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// hubSpan is a piece of a line in one colour.
type hubSpan struct {
	text string
	col  vt.Color
	attr vt.Attr
}

func spansWidth(spans []hubSpan) int {
	w := 0
	for _, sp := range spans {
		w += runewidth.StringWidth(sp.text)
	}
	return w
}

// flowChips puts chips next to each other, two spaces apart, and starts a new line when one
// does not fit.
func flowChips(chips [][]hubSpan, w int) [][]hubSpan {
	var lines [][]hubSpan
	used := 0
	for _, chip := range chips {
		need := spansWidth(chip)
		if len(lines) == 0 || used+2+need > w {
			lines, used = append(lines, nil), 0
		}
		last := len(lines) - 1
		if used > 0 {
			lines[last] = append(lines[last], hubSpan{text: "  "})
			used += 2
		}
		lines[last] = append(lines[last], chip...)
		used += need
	}
	return lines
}

// wrapText breaks text into lines of at most w cells, without blank lines at either end.
func wrapText(text string, w int) []string {
	var out []string
	for _, para := range strings.Split(strings.Trim(text, "\r\n\t "), "\n") {
		lines, _, _ := render.WrapCells(strings.TrimRight(para, "\r\t "), 0, max(1, w))
		for i, ln := range lines {
			if i > 0 {
				ln = strings.TrimLeft(ln, " ")
			}
			out = append(out, ln)
		}
	}
	return out
}

// previewText is the first n lines that say something, and ends in … if there is more.
func previewText(text string, w, n int) []string {
	text = strings.TrimSpace(text)
	more := false
	// Wrapping a long answer for a few lines of it would cost too much on every frame.
	if room := 4 * w * (n + 1); len(text) > room {
		text, more = strings.ToValidUTF8(text[:room], ""), true
	}
	var lines []string
	for _, ln := range wrapText(text, w) {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) > n {
		lines, more = lines[:n], true
	}
	if more && len(lines) > 0 {
		last := strings.TrimRight(lines[len(lines)-1], " ")
		if runewidth.StringWidth(last)+2 > w {
			last = runewidth.Truncate(last, max(1, w-2), "")
			if at := strings.LastIndexByte(last, ' '); at > len(last)/2 {
				last = last[:at]
			}
			last = strings.TrimRight(last, " ")
		}
		lines[len(lines)-1] = last + " …"
	}
	return lines
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimRight(line, "\r\t ")
}
