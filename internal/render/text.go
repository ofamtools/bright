package render

import (
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
)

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
		cur, used := "", 0 // the line so far and its cells
		for _, word := range strings.Fields(para) {
			w := wordCells(word)
			if cur != "" && used+1+w <= width {
				cur, used = cur+" "+word, used+1+w
				continue
			}
			if cur != "" {
				out = append(out, cur)
			}
			for w > width {
				head := headCells(word, width)
				out = append(out, head)
				word = word[len(head):]
				w = wordCells(word)
			}
			cur, used = word, w
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

// wordCells is the width of a word. Most words are plain letters, which need no table.
func wordCells(word string) int {
	for i := range len(word) {
		if word[i] >= 0x7f || word[i] < ' ' {
			return StringWidth(word)
		}
	}
	return len(word)
}

// headCells is the start of a word that fits into width cells, and at least one rune of it.
func headCells(word string, width int) string {
	used := 0
	for i, r := range word {
		w := runewidth.RuneWidth(r)
		if i > 0 && used+w > width {
			return word[:i]
		}
		used += w
	}
	return word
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

// WrapCells wraps text at word boundaries to width terminal cells, keeping every space,
// and returns the row and column of the cursor, a rune index, in the result.
func WrapCells(text string, cursor, width int) ([]string, int, int) {
	if width < 1 {
		width = 1
	}
	runes := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	runeCellWidth := func(r rune) int {
		if r == '\t' {
			return 1
		}
		rw := runewidth.RuneWidth(r)
		if rw < 0 {
			return 0
		}
		return rw
	}

	var lines []string
	var cur []rune
	curW := 0
	curRow, curCol := 0, 0
	placed := false

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\r' {
			if i == cursor && !placed {
				curRow, curCol, placed = len(lines), curW, true
			}
			continue
		}
		if r == '\n' {
			if i == cursor && !placed {
				curRow, curCol, placed = len(lines), curW, true
			}
			lines = append(lines, string(cur))
			cur = cur[:0]
			curW = 0
			continue
		}

		// Soft-wrap at the start of a word if the word overflows this line
		// but fits on a fresh line.
		if !unicode.IsSpace(r) && curW > 0 && (i == 0 || unicode.IsSpace(runes[i-1])) {
			wordW := 0
			for j := i; j < len(runes) && !unicode.IsSpace(runes[j]); j++ {
				wordW += runeCellWidth(runes[j])
			}
			if curW+wordW > width && wordW <= width {
				lines = append(lines, string(cur))
				cur = cur[:0]
				curW = 0
			}
		}

		rw := runeCellWidth(r)
		if curW > 0 && rw > 0 && curW+rw > width {
			lines = append(lines, string(cur))
			cur = cur[:0]
			curW = 0
		}
		if i == cursor && !placed {
			curRow, curCol, placed = len(lines), curW, true
		}
		cur = append(cur, r)
		curW += rw
	}
	if !placed {
		curRow = len(lines)
		curCol = curW
	}
	lines = append(lines, string(cur))
	return lines, curRow, curCol
}

// StringWidth returns the terminal cell width of s.
func StringWidth(s string) int { return runewidth.StringWidth(s) }

// Truncate cuts s to max runes and marks the cut.
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// WindowLine slices a single-line input around its cursor so long text scrolls horizontally.
func WindowLine(text string, cursor, width int) (string, int) {
	if width < 2 {
		return "", 0
	}
	runes := []rune(text)
	cursor = max(0, min(cursor, len(runes)))
	if len(runes) < width {
		return string(runes), cursor
	}
	start := 0
	if cursor >= width-1 {
		start = cursor - (width - 2)
	}
	if start+width > len(runes)+1 {
		start = max(0, len(runes)+1-width)
	}
	end := min(len(runes), start+width)
	return string(runes[start:end]), cursor - start
}

// Clock shows a local time of day, or a dash for no time.
func Clock(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("15:04:05")
}
