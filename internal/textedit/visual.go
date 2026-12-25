package textedit

import (
	"unicode"

	"github.com/mattn/go-runewidth"
)

// WrapMode selects the screen wrapping algorithm used to determine visual line
// boundaries for line-scoped Readline operations (start, end, kill-start, kill-end).
type WrapMode uint8

const (
	// WrapCells wraps at word boundaries by terminal cell width, matching render.WrapCells.
	WrapCells WrapMode = iota
	// WrapInput hard-wraps at a fixed rune width (minimum 4), matching render.WrapInput.
	WrapInput
)

// lineSpan describes one logical or visual line's rune index boundaries in a Buffer.
// Start is inclusive; End is the exclusive end of line content (excluding any trailing
// line break); NextStart is the start of the following line (equal to End for soft wraps,
// after '\n' for hard line breaks, or len(runes) on the final line).
type lineSpan struct {
	Start     int
	End       int
	NextStart int
	SoftEnd   bool
}

func runeCellWidth(r rune) int {
	if r == '\t' {
		return 1
	}
	rw := runewidth.RuneWidth(r)
	if rw < 0 {
		return 0
	}
	return rw
}

// logicalLineAt returns the newline-delimited logical line containing cursor.
func logicalLineAt(runes []rune, cursor int) lineSpan {
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	start := cursor
	for start > 0 && runes[start-1] != '\n' {
		start--
	}
	nl := cursor
	for nl < len(runes) && runes[nl] != '\n' {
		nl++
	}
	end := nl
	nextStart := nl
	if nl < len(runes) {
		if end > start && runes[end-1] == '\r' {
			end--
		}
		nextStart = nl + 1
	}
	return lineSpan{Start: start, End: end, NextStart: nextStart, SoftEnd: false}
}

// wrapCellsLineAt returns the visual line containing cursor using the exact same
// word-boundary cell wrapping rules as render.WrapCells.
func wrapCellsLineAt(runes []rune, cursor, width int) lineSpan {
	if width < 1 {
		width = 1
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	lineStart := 0
	curW := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\r' {
			continue
		}
		if r == '\n' {
			end := i
			if end > lineStart && runes[end-1] == '\r' {
				end--
			}
			nextStart := i + 1
			if cursor >= lineStart && cursor < nextStart {
				return lineSpan{Start: lineStart, End: end, NextStart: nextStart, SoftEnd: false}
			}
			lineStart = nextStart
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
				if cursor >= lineStart && cursor < i {
					return lineSpan{Start: lineStart, End: i, NextStart: i, SoftEnd: true}
				}
				lineStart = i
				curW = 0
			}
		}

		rw := runeCellWidth(r)
		if curW > 0 && rw > 0 && curW+rw > width {
			if cursor >= lineStart && cursor < i {
				return lineSpan{Start: lineStart, End: i, NextStart: i, SoftEnd: true}
			}
			lineStart = i
			curW = 0
		}
		curW += rw
	}
	return lineSpan{Start: lineStart, End: len(runes), NextStart: len(runes), SoftEnd: false}
}

// wrapInputLineAt returns the visual line containing cursor using the exact same
// fixed rune-width wrapping rules as render.WrapInput.
func wrapInputLineAt(runes []rune, cursor, width int) lineSpan {
	if width < 4 {
		width = 4
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	lineStart := 0
	curLen := 0
	for i, r := range runes {
		if r == '\n' {
			end := i
			if end > lineStart && runes[end-1] == '\r' {
				end--
			}
			nextStart := i + 1
			if cursor >= lineStart && cursor < nextStart {
				return lineSpan{Start: lineStart, End: end, NextStart: nextStart, SoftEnd: false}
			}
			lineStart = nextStart
			curLen = 0
			continue
		}
		if curLen >= width {
			if cursor >= lineStart && cursor < i {
				return lineSpan{Start: lineStart, End: i, NextStart: i, SoftEnd: true}
			}
			lineStart = i
			curLen = 0
		}
		curLen++
	}
	return lineSpan{Start: lineStart, End: len(runes), NextStart: len(runes), SoftEnd: false}
}
