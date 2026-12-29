package fable

import (
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// line is a single-line text input with readline editing.
type line struct {
	buf   *textedit.Buffer
	limit int
}

func newLine(initial string, limit int) *line {
	return &line{buf: textedit.New(initial), limit: limit}
}

func (l *line) text() string { return l.buf.String() }
func (l *line) empty() bool  { return l.buf.Len() == 0 }
func (l *line) clear()       { l.buf.Clear() }
func (l *line) set(s string) { l.buf.Set(s) }

// handle consumes text entry and readline editing keys.
func (l *line) handle(k keymap.Key) bool {
	if k.Rune != 0 && l.buf.Len() >= l.limit {
		return true
	}
	return l.buf.HandleReadline(k)
}

// draw shows the text in w cells, scrolled so the cursor stays visible.
func (l *line) draw(p pen, x, y, w int, fg vt.Color, active bool, placeholder string) {
	if w < 1 {
		return
	}
	runes := []rune(l.buf.String())
	if len(runes) == 0 {
		p.cellA(x, y, w, placeholder, p.c().Muted, italic)
		if active {
			p.cursor(x, y)
		}
		return
	}
	cur := min(l.buf.Cursor(), len(runes))
	start, used := cur, 0
	for start > 0 && used+runewidth.RuneWidth(runes[start-1]) <= w-1 {
		start--
		used += runewidth.RuneWidth(runes[start])
	}
	end, width := start, 0
	for end < len(runes) && width+runewidth.RuneWidth(runes[end]) <= w {
		width += runewidth.RuneWidth(runes[end])
		end++
	}
	p.cell(x, y, w, string(runes[start:end]), fg)
	if active {
		p.cursor(x+used, y)
	}
}
