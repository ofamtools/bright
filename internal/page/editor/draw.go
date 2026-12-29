package editor

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/modal"
	"ofam.dev/o-term/vt"
)

// chrome is the lines around the rows: the head above them, and the place and the keys below.
const chrome = 4

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	f := p.cur
	if f == nil {
		drawEmpty(c)
		return
	}
	if r.W < 20 || r.H <= chrome {
		return
	}
	p.drawHead(c)
	body := render.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H - chrome}
	f.lens().draw(c, body, p.search.Text())
	p.drawFoot(c)
}

func drawEmpty(c page.Canvas) {
	r, pal := c.Area, c.Palette
	for i, line := range []string{
		"No file is open.",
		"Go to a file on Files (g f) and press i to edit it here.",
		"From a shell: bright file edit --path FILE",
	} {
		c.Screen.DrawTruncated(r.X+2, r.Y+1+i*2, r.W-4, line, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawHead(c page.Canvas) {
	f, r, pal, scr := p.cur, c.Area, c.Palette, c.Screen
	mode, color := "NORMAL", pal.Cyan
	switch {
	case !f.inText():
		mode, color = strings.ToUpper(string(f.lens().view())), pal.Violet
	case f.editor().Mode() == modal.Insert:
		mode, color = "INSERT", pal.Emerald
	case f.editor().Selecting():
		mode, color = strings.ToUpper(string(f.editor().Mode())), pal.Amber
	}
	end := r.X + r.W
	x := scr.DrawBadge(r.X+1, r.Y, end, mode, pal.Bg, color, true) + 1
	x = scr.DrawTruncated(x, r.Y, end-x, f.name(), pal.Text, pal.Bg, vt.AttrBold) + 1
	switch {
	case f.dirty():
		x = scr.DrawText(x, r.Y, end-x, "● not saved", pal.Orange, pal.Bg, vt.AttrBold) + 1
	case f.onDisk() == "":
		x = scr.DrawText(x, r.Y, end-x, "new", pal.Lime, pal.Bg, 0) + 1
	}
	if n := len(p.Dirty()); n > 1 || n == 1 && !f.dirty() {
		x = scr.DrawText(x, r.Y, end-x, map[bool]string{true: "1 other file", false: fmt.Sprintf("%d files", n)}[n == 1]+" not saved (alt+n)", pal.Orange, pal.Bg, 0) + 1
	}
	var views []string
	for _, v := range f.views() {
		name := string(v)
		if v == f.lens().view() {
			name = "[" + name + "]"
		}
		views = append(views, name)
	}
	right := strings.Join(views, " ") + " "
	if at := end - len(right); at > x {
		scr.DrawText(at, r.Y, len(right), right, pal.Muted, pal.Bg, 0)
		end = at
	}
	scr.DrawTruncated(x, r.Y, end-x-1, f.folder(), pal.Muted, pal.Bg, 0)
}

func (p *Page) drawFoot(c page.Canvas) {
	f, r, pal := p.cur, c.Area, c.Palette
	y := r.Y + r.H - 2
	c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	c.Screen.DrawTruncated(r.X+1, y, r.W-2, f.lens().where(), pal.Text, pal.Surface, 0)
	c.Screen.DrawTruncated(r.X+1, y+1, r.W-2, f.lens().hint(), pal.Muted, pal.Bg, 0)
}
