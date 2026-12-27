package renderer

import (
	"iter"
	"strings"

	"github.com/mattn/go-runewidth"

	"bright/internal/tui/value"
	"bright/internal/tui/views"
)

func width(text string) int {
	for i := range len(text) {
		if text[i] < ' ' || text[i] > '~' {
			return runewidth.StringWidth(text)
		}
	}
	return len(text)
}

func runeWidth(r rune) int {
	if r >= ' ' && r <= '~' {
		return 1
	}
	return runewidth.RuneWidth(r)
}

func firstLine(text string) string {
	if at := strings.IndexAny(text, "\r\n"); at >= 0 {
		return text[:at]
	}
	return text
}

// piece is a part of a text on one line of the screen.
type piece struct {
	rect   value.Rect
	text   string
	style  value.Style
	repeat bool
}

// flow puts runs one behind the other. A run that wraps begins a line of its own.
func flow(runs []views.TextRun, r value.Rect) iter.Seq[piece] {
	return func(yield func(piece) bool) {
		x, y := r.X, r.Y
		put := func(text string, run *views.TextRun) bool {
			w := width(text)
			if w == 0 || y >= r.Y+r.H {
				return true
			}
			x += w
			return yield(piece{value.Rect{X: x - w, Y: y, W: w, H: 1}, text, run.Style, run.Repeat})
		}
		for i := range runs {
			run := &runs[i]
			left := r.X + r.W - x
			switch {
			case left <= 0:
				return
			case run.Repeat:
				lines := 1
				if run.Wrap {
					lines = r.H
				}
				text := repeated(run.Text, left)
				for range lines {
					if !put(text, run) {
						return
					}
					if run.Wrap {
						x, y = r.X, y+1
					}
				}
			case run.Wrap:
				for _, line := range wrap(run.Text, r.W) {
					x = r.X
					if !put(line, run) {
						return
					}
					y++
				}
			default:
				if !put(fitted(firstLine(run.Text), left, run.Cut), run) {
					return
				}
			}
		}
	}
}

func repeated(text string, w int) string {
	if n := width(text); n > 0 {
		return strings.Repeat(text, w/n)
	}
	return ""
}

// fitted is a text in no more than w cells.
func fitted(text string, w int, cut bool) string {
	switch {
	case width(text) <= w:
		return text
	case cut:
		return runewidth.Truncate(text, w, "")
	}
	return runewidth.Truncate(text, w, "…")
}

// wrap breaks a text between words, and a word only when it is longer than a line.
func wrap(text string, w int) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		now := ""
		for _, word := range strings.Fields(line) {
			if now != "" && width(now)+1+width(word) <= w {
				now += " " + word
				continue
			}
			if now != "" {
				out = append(out, now)
			}
			for w > 0 && width(word) > w {
				head := runewidth.Truncate(word, w, "")
				if head == "" {
					break
				}
				out, word = append(out, head), word[len(head):]
			}
			now = word
		}
		out = append(out, now)
	}
	return out
}

func textSize(runs []views.TextRun, room int) value.Size {
	s := value.Size{H: 1}
	for i := range runs {
		run := &runs[i]
		switch {
		case run.Repeat: // it takes what it gets
		case run.Wrap:
			lines := wrap(run.Text, room)
			for _, line := range lines {
				s.W = max(s.W, width(line))
			}
			s.H = max(s.H, len(lines))
		default:
			s.W += width(firstLine(run.Text))
		}
	}
	s.W = min(s.W, room)
	return s
}

// inputLine is the part of an input that fits, with the cell of its cursor.
func inputLine(in views.InputModel, w int) (string, int) {
	text := []rune(in.Text)
	if in.Secret {
		text = []rune(strings.Repeat("•", len(text)))
	}
	at, from := max(0, min(in.Cursor, len(text))), 0
	for from < at && width(string(text[from:at])) >= w {
		from++
	}
	return runewidth.Truncate(string(text[from:]), w, ""), width(string(text[from:at]))
}
