package input

import (
	"fmt"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	s, pal, box := c.Screen, c.Palette, c.Area
	s.DrawBox(box, pal.Focus, pal.Surface, true)
	x, w := box.X+2, box.W-4
	footer := box.Y + box.H - 2

	y := p.drawContext(c, x, box.Y+1, w)
	s.DrawHLine(x, y, w, pal.Border, pal.Surface)
	p.drawEditor(c, x, y+1, w, footer)

	foot := "j/k scroll info · h/l/w/b/0/$ Vim motions · i/a insert · enter confirm · esc close"
	if p.insert {
		foot = "enter confirm · alt+enter newline · esc normal · Readline (ctrl+a/e/w/u/k/y)"
	}
	s.DrawTruncated(x, footer, w, foot, pal.Muted, pal.Surface, 0)
}

// drawContext returns the row below the context.
func (p *Page) drawContext(c page.Canvas, x, y, w int) int {
	s, pal := c.Screen, c.Palette
	lines := p.context(w)
	rows := contextRows(len(lines), c.Area.H)
	end := min(len(lines), p.top+rows)
	badgeY := y
	for _, l := range lines[min(p.top, end):end] {
		switch l.part {
		case title:
			s.DrawText(x, y, w, l.text, pal.Accent, pal.Surface, vt.AttrBold)
		case body:
			s.DrawText(x, y, w, l.text, pal.Text, pal.Surface, 0)
		case hint:
			s.DrawText(x, y, w, l.text, pal.Muted, pal.Surface, vt.AttrItalic)
		}
		y++
	}
	if len(lines) > rows {
		badge := fmt.Sprintf("info %d-%d/%d", p.top+1, end, len(lines))
		s.DrawText(x+max(0, w-len(badge)), badgeY, len(badge), badge, pal.Amber, pal.Surface, vt.AttrBold)
	}
	return y
}

// drawEditor draws the mode line at y and the text from there to the footer.
func (p *Page) drawEditor(c page.Canvas, x, y, w, footer int) {
	s, pal := c.Screen, c.Palette
	text := p.text.String()
	width := max(w-2, 12)
	lines, row, col := render.WrapInput(text, p.text.Cursor(), width)

	mode, fg, bg := "NORMAL", pal.Cyan, pal.SurfaceHi
	if p.insert {
		mode, fg, bg = "INSERT", pal.Bg, pal.Emerald
	}
	next := s.DrawBadge(x, y, x+w, mode, fg, bg, true) + 1
	s.DrawTruncated(next, y, max(x+w-next, 0), fmt.Sprintf("%d chars · %d lines", len([]rune(text)), len(lines)), pal.Muted, pal.Surface, 0)
	y++

	h := max(1, footer-y)
	s.FillRect(render.Rect{X: x, Y: y, W: w, H: h}, ' ', pal.Text, pal.Bg, 0)
	top := max(0, row-h+1)
	if text == "" {
		s.DrawTruncated(x+1, y, width, "type your response… (alt+enter newline)", pal.Muted, pal.Bg, vt.AttrItalic)
	}
	for i, l := range lines[top:min(len(lines), top+h)] {
		s.DrawText(x+1, y+i, width, l, pal.Text, pal.Bg, 0)
	}
	if p.insert {
		s.SetCursor(x+1+min(col, width-1), y+row-top, true)
	}
	if len(lines) > h {
		badge := fmt.Sprintf("L%d-%d/%d", top+1, min(len(lines), top+h), len(lines))
		s.DrawText(x+max(0, w-len(badge)), y-1, len(badge), badge, pal.Cyan, pal.Surface, 0)
	}
}
