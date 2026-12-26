package runs

import (
	"regexp"
	"strings"

	"bright/internal/render"
)

// Colours and cursor moves of a terminal, which mean nothing in a text.
var escapes = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|[@-_])")

func clean(text string) string {
	text = escapes.ReplaceAllString(strings.ReplaceAll(text, "\r\n", "\n"), "")
	return strings.ReplaceAll(text, "\t", "    ")
}

// wrap breaks the lines to the width of the page, and keeps the last page in sight.
func (o *output) wrap(width, rows int) {
	if o.width != width || o.lines == nil {
		o.lines, o.width = nil, width
		for _, line := range o.text {
			o.lines = append(o.lines, breakLine(line, width)...)
		}
	}
	o.top = max(0, min(o.top, len(o.lines)-rows))
}

// breakLine cuts a line where the width ends, so that columns and indents stay as printed.
func breakLine(line string, width int) []string {
	if render.StringWidth(line) <= width {
		return []string{line}
	}
	var out []string
	cur, w := strings.Builder{}, 0
	for _, r := range line {
		rw := render.StringWidth(string(r))
		if w+rw > width {
			out = append(out, cur.String())
			cur.Reset()
			w = 0
		}
		cur.WriteRune(r)
		w += rw
	}
	return append(out, cur.String())
}

// tail is the last n lines that say something, and how many lines there are.
func (o output) tail(n int) (last []string, all int) {
	for i := len(o.text) - 1; i >= 0 && len(last) < n; i-- {
		if strings.TrimSpace(o.text[i]) != "" {
			last = append([]string{o.text[i]}, last...)
		}
	}
	return last, len(o.text)
}
