package runs

import (
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// block is some lines that are drawn together, or not at all.
type block struct {
	h       int
	focused bool
	draw    func(y int)
}

// drawStack draws the blocks from the top of an area, or from further down when the one in
// focus would not be in sight. It returns the first line below them.
func drawStack(c page.Canvas, area render.Rect, blocks []block) int {
	end, first := 0, 0
	for i, b := range blocks {
		end += b.h
		if b.focused {
			for ; end > area.H && first < i; first++ {
				end -= blocks[first].h
			}
			break
		}
	}
	y, i := area.Y, first
	for ; i < len(blocks) && y+blocks[i].h <= area.Y+area.H; i++ {
		blocks[i].draw(y)
		y += blocks[i].h
	}
	if first > 0 {
		c.Screen.DrawText(area.X+area.W-1, area.Y, 1, "↑", c.Palette.Cyan, c.Palette.Bg, vt.AttrBold)
	}
	if i < len(blocks) {
		c.Screen.DrawText(area.X+area.W-1, area.Y+area.H-1, 1, "↓", c.Palette.Cyan, c.Palette.Bg, vt.AttrBold)
	}
	return y
}

func blank() block { return block{h: 1, draw: func(int) {}} }

// texts is a block for each line of a text.
func texts(c page.Canvas, x, w int, lines []string, fg vt.Color, attr vt.Attr) []block {
	out := make([]block, 0, len(lines))
	for _, line := range lines {
		out = append(out, block{h: 1, draw: func(y int) { c.Screen.DrawTruncated(x, y, w, line, fg, c.Palette.Bg, attr) }})
	}
	return out
}

func heading(c page.Canvas, x, w int, title, more string) block {
	return block{h: 1, draw: func(y int) {
		end := c.Screen.DrawTruncated(x, y, w, title, c.Palette.Cyan, c.Palette.Bg, vt.AttrBold)
		c.Screen.DrawTruncated(end+2, y, x+w-end-2, more, c.Palette.Muted, c.Palette.Bg, 0)
	}}
}

const labelW = 15

// labelled is a label with a text beside it, over as many lines as it needs, up to most.
func labelled(c page.Canvas, x, w int, label, text string, most int) []block {
	x, w = x+1, w-1 // where the texts of the settings start
	lines := render.Wrap(text, w-labelW)
	if len(lines) > most {
		lines = lines[:most]
		lines[most-1] = render.Truncate(lines[most-1]+" …", w-labelW)
	}
	out := texts(c, x+labelW, w-labelW, lines, c.Palette.Text, 0)
	if len(out) > 0 {
		first := out[0].draw
		out[0].draw = func(y int) {
			c.Screen.DrawText(x-1, y, labelW-1, label, c.Palette.Muted, c.Palette.Bg, 0)
			first(y)
		}
	}
	return out
}

// rowBack fills a row that has the focus and marks it. Dim is the row of the other side.
func rowBack(c page.Canvas, x, y, w, h int, focused, dim bool) vt.Color {
	pal := c.Palette
	switch {
	case focused && c.Live:
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: h}, ' ', pal.Text, pal.FocusBg, 0)
		for i := range h {
			c.Screen.SetCell(x-1, y+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
		return pal.FocusBg
	case focused || dim:
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: h}, ' ', pal.Text, pal.Surface, 0)
		return pal.Surface
	}
	return pal.Bg
}

func hit(c page.Canvas, x, y, w, h int, kind string, index, sub int) {
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: h}, Scope: "page", Kind: kind, Index: index, Sub: sub})
}
