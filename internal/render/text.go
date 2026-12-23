package render

import "strings"

// Wrap breaks text at word boundaries, keeping its own line breaks.
func Wrap(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		var cur []rune
		flush := func() {
			out = append(out, string(cur))
			cur = cur[:0]
		}
		for _, word := range strings.Fields(para) {
			wr := []rune(word)
			if len(cur) > 0 && len(cur)+1+len(wr) <= width {
				cur = append(cur, ' ')
				cur = append(cur, wr...)
				continue
			}
			if len(cur) > 0 {
				flush()
			}
			for len(wr) > width {
				out = append(out, string(wr[:width]))
				wr = wr[width:]
			}
			cur = append(cur, wr...)
		}
		if len(cur) > 0 {
			flush()
		}
	}
	return out
}

// WrapInput breaks editable text at exactly width runes, keeping every space, and
// returns the cursor's row and column in the result.
func WrapInput(text string, cursor, width int) ([]string, int, int) {
	if width < 4 {
		width = 4
	}
	runes := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	lines := []string{""}
	var cur []rune
	curRow, curCol := 0, 0
	placed := false
	for i, r := range runes {
		if i == cursor {
			curRow = len(lines) - 1
			curCol = len(cur)
			placed = true
		}
		if r == '\n' {
			lines[len(lines)-1] = string(cur)
			lines = append(lines, "")
			cur = cur[:0]
			continue
		}
		if len(cur) >= width {
			lines[len(lines)-1] = string(cur)
			lines = append(lines, "")
			cur = cur[:0]
		}
		cur = append(cur, r)
	}
	lines[len(lines)-1] = string(cur)
	if !placed {
		curRow = len(lines) - 1
		curCol = len(cur)
	}
	return lines, curRow, curCol
}

// Truncate cuts s to max runes and marks the cut.
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
