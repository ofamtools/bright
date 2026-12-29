package editor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/modal"
	"ofam.dev/o-term/vt"
)

const tabWidth = 4

// glyph is where a character of a line is drawn: on which of its rows, and from which cell on.
type glyph struct {
	r           rune
	row, x, wid int
}

// layout places the characters of a line in rows of w cells, or on one row for w 0. There is
// one more at the end, for the cursor after the last character.
func layout(line string, w int) []glyph {
	out := make([]glyph, 0, len(line)+1)
	row, x := 0, 0
	for _, r := range line + " " {
		wid := runewidth.RuneWidth(r)
		switch {
		case r == '\t':
			wid = tabWidth - x%tabWidth
		case wid < 1 || r < ' ':
			wid = 1
		}
		if w > 0 && x+wid > w && x > 0 {
			row, x = row+1, 0
		}
		out = append(out, glyph{r, row, x, wid})
		x += wid
	}
	return out
}

func rowsOf(line string, w int) int {
	if w <= 0 || len(line) < w && !strings.Contains(line, "\t") {
		return 1
	}
	all := layout(line, w)
	return all[len(all)-1].row + 1
}

// textLens shows the text, with Vim keys.
type textLens struct {
	file    *file
	wrap    bool
	numbers bool
	left    int // the first cell in view when lines are not wrapped
}

func (t *textLens) view() view                          { return viewText }
func (t *textLens) look(wrap, numbers bool)             { t.wrap, t.numbers = wrap, numbers }
func (t *textLens) settle(domain.FilterMatcher)         {}
func (t *textLens) column(int)                          {}
func (t *textLens) wheel(delta int)                     { t.file.editor().Scroll(delta * 3) }
func (t *textLens) choose(row int)                      { t.file.editor().Go(modal.Pos{Line: row}) }
func (t *textLens) place() int                          { return t.file.editor().Offset(t.file.editor().Cursor()) }
func (t *textLens) command(page.Command) []page.Effect  { return nil }
func (t *textLens) answer(string, string) []page.Effect { return nil }

func (t *textLens) open(at int) string {
	t.file.editor().Go(t.file.editor().At(at))
	return ""
}

func (t *textLens) click(in page.Click) {
	if in.Kind == "line" {
		t.file.editor().Go(modal.Pos{Line: in.Index, Col: in.Sub})
	}
}

func (t *textLens) facts(out *page.Facts) {
	ed := t.file.editor()
	out.TakesKeys, out.Editing = true, ed.Mode() == modal.Insert
	out.Caret, out.TextLen = ed.Cursor().Col, ed.LineLen(ed.Cursor().Line)
	if out.Editing {
		out.EditText = ed.Line(ed.Cursor().Line)
	}
}

func (t *textLens) numbersWidth() int {
	if !t.numbers {
		return 1
	}
	return max(3, len(fmt.Sprint(t.file.editor().Lines()))) + 2
}

func (t *textLens) size(w, h, scrolloff int, _ bool) {
	ed := t.file.editor()
	w = max(1, w-t.numbersWidth()-1)
	if t.wrap {
		t.left = 0
		ed.Settle(h, scrolloff, func(line int) int { return rowsOf(ed.Line(line), w) })
		return
	}
	ed.Settle(h, scrolloff, nil)
	at := layout(ed.Line(ed.Cursor().Line), 0)[ed.Cursor().Col]
	t.left = max(0, min(t.left, at.x), at.x+at.wid-w)
}

func (t *textLens) where() string {
	ed := t.file.editor()
	at := ed.Cursor()
	out := fmt.Sprintf("line %d of %d · column %d", at.Line+1, ed.Lines(), at.Col+1)
	if doc := t.file.jsonNow(); doc != nil && t.file.parsed() {
		out += " · " + doc.At(ed.Offset(at)).Path()
	}
	if wrong := t.file.wrong(); wrong != "" && t.file.parsed() {
		out += " · " + wrong
	}
	if ed.Typed() != "" {
		out += " · " + ed.Typed()
	}
	return out
}

func (t *textLens) hint() string {
	if t.file.typing() {
		return "esc normal · ctrl+s save"
	}
	out := "i type · v select · u undo · ctrl+s save"
	if len(t.file.views()) > 1 {
		out += " · tab next view"
	}
	return out
}

func (t *textLens) draw(c page.Canvas, r render.Rect, _ string) {
	ed, pal := t.file.editor(), c.Palette
	gutter := t.numbersWidth()
	w := max(1, r.W-gutter-1)
	wrap := 0
	if t.wrap {
		wrap = w
	}
	cursor := ed.Cursor()
	skip := 0 // rows of a line that is higher than the view
	if cursor.Line == ed.Top() && wrap > 0 {
		skip = max(0, layout(ed.Line(cursor.Line), wrap)[cursor.Col].row-r.H+1)
	}
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "text"})
	y := r.Y - skip
	for line := ed.Top(); line < ed.Lines() && y < r.Y+r.H; line++ {
		y += t.drawLine(c, r, y, line, gutter, wrap, w)
	}
	for ; y < r.Y+r.H; y++ {
		c.Screen.DrawText(r.X+gutter-2, y, 1, "~", pal.Border, pal.Bg, 0)
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y-1, ed.Top(), min(r.H, ed.Lines()-ed.Top()), ed.Lines(), pal, pal.Bg)
}

func (t *textLens) drawLine(c page.Canvas, r render.Rect, y, line, gutter, wrap, w int) int {
	ed, pal := t.file.editor(), c.Palette
	in := func(y int) bool { return y >= r.Y && y < r.Y+r.H }
	text := ed.Line(line)
	all := layout(text, wrap)
	rows := all[len(all)-1].row + 1
	cursor := ed.Cursor()
	here := cursor.Line == line
	if t.numbers && in(y) {
		fg := pal.Muted
		if here {
			fg = pal.Amber
		}
		c.Screen.DrawText(r.X, y, gutter-1, fmt.Sprintf("%*d", gutter-2, line+1), fg, pal.Bg, 0)
	}
	ink := t.colors(text, pal)
	from, to, selecting := ed.Selection()
	matches := ed.Matches(line)
	for col, g := range all {
		x := g.x
		if wrap == 0 {
			if x -= t.left; x < 0 || x >= w {
				continue
			}
		}
		if !in(y + g.row) {
			continue
		}
		last := col == len(all)-1
		at := modal.Pos{Line: line, Col: col}
		fg, bg, attrs := pal.Text, pal.Bg, vt.Attr(0)
		if !last {
			fg = ink[col]
		}
		if !last && slices.ContainsFunc(matches, func(m [2]int) bool { return col >= m[0] && col < m[1] }) {
			fg, bg, attrs = searchbox.HighlightStyle(fg, bg, attrs, pal)
		}
		if selecting && !at.Before(from) && (at.Before(to) || ed.Mode() == modal.VisualLines && line <= to.Line) {
			bg = pal.FocusBg
		}
		if here && col == cursor.Col && c.Live {
			if ed.Mode() == modal.Insert {
				bg, attrs = pal.FocusBg, attrs|vt.AttrUnderline
				fg = pal.Focus
			} else {
				fg, bg = pal.Bg, pal.Focus
			}
		}
		sx := r.X + gutter + x
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: sx, Y: y + g.row, W: g.wid, H: 1}, Scope: "page", Kind: "line", Index: line, Sub: col})
		ch := string(g.r)
		if g.r < ' ' || g.r == 0x7f || g.r == '\ufeff' {
			ch = " "
			if g.r != '\t' {
				ch, fg = "·", pal.Muted
			}
		}
		c.Screen.FillRect(render.Rect{X: sx, Y: y + g.row, W: min(g.wid, w-x), H: 1}, ' ', fg, bg, attrs)
		c.Screen.DrawText(sx, y+g.row, min(g.wid, w-x), ch, fg, bg, attrs)
	}
	return rows
}

// colors gives each character of a line its colour, by what it is in JSON or Markdown.
func (t *textLens) colors(line string, pal render.Palette) []vt.Color {
	runes := []rune(line)
	out := make([]vt.Color, len(runes))
	paint := func(from, to int, c vt.Color) {
		for i := from; i < to; i++ {
			out[i] = c
		}
	}
	paint(0, len(runes), pal.Text)
	switch t.file.form() {
	case formMarkdown:
		bare := strings.TrimLeft(line, " ")
		switch {
		case strings.HasPrefix(bare, "#"):
			paint(0, len(runes), pal.Cyan)
		case strings.HasPrefix(bare, ">"):
			paint(0, len(runes), pal.TextDim)
		case strings.HasPrefix(bare, "```"):
			paint(0, len(runes), pal.Muted)
		}
	case formTable:
		if t.file.tableNow() == nil {
			break
		}
		sep, col, quoted := rune(t.file.tableNow().Separator()), 0, false
		wheel := []vt.Color{pal.Text, pal.Cyan, pal.Emerald, pal.Amber, pal.Violet, pal.Blue}
		for i, r := range runes {
			if r == '"' {
				quoted = !quoted
			}
			if out[i] = wheel[col%len(wheel)]; r == sep && !quoted {
				out[i] = pal.Muted
				col++
			}
		}
	case formJSON:
		for i := 0; i < len(runes); {
			switch r := runes[i]; {
			case r == '"':
				end := i + 1
				for end < len(runes) && runes[end] != '"' {
					if runes[end] == '\\' {
						end++
					}
					end++
				}
				end = min(end+1, len(runes))
				color := pal.Emerald
				if rest := strings.TrimLeft(string(runes[end:min(len(runes), end+8)]), " "); strings.HasPrefix(rest, ":") {
					color = pal.Blue
				}
				paint(i, end, color)
				i = end
			case strings.ContainsRune("{}[],:", r):
				out[i] = pal.Muted
				i++
			default:
				end := i + 1
				for end < len(runes) && !strings.ContainsRune("{}[],:\"", runes[end]) {
					end++
				}
				color := pal.Amber
				if r == 't' || r == 'f' || r == 'n' {
					color = pal.Violet
				}
				paint(i, end, color)
				i = end
			}
		}
	}
	return out
}
