package neon

import (
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

type canvas struct {
	scr  *render.Screen
	rect render.Rect
	pal  render.Palette
	live bool
}

func newCanvas(s *render.Screen, r render.Rect, pal render.Palette, live bool) canvas {
	return canvas{scr: s, rect: r, pal: pal, live: live}
}

func (c canvas) w() int                  { return c.rect.W }
func (c canvas) h() int                  { return c.rect.H }
func (c canvas) palette() render.Palette { return c.pal }
func (c canvas) isLive() bool            { return c.live }

func (c canvas) sub(x, y, w, h int) canvas {
	x0 := max(c.rect.X+x, c.rect.X)
	y0 := max(c.rect.Y+y, c.rect.Y)
	x1 := min(c.rect.X+x+w, c.rect.X+c.rect.W)
	y1 := min(c.rect.Y+y+h, c.rect.Y+c.rect.H)
	if x1 < x0 {
		x1 = x0
	}
	if y1 < y0 {
		y1 = y0
	}
	return canvas{
		scr:  c.scr,
		rect: render.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0},
		pal:  c.pal,
		live: c.live,
	}
}

func (c canvas) fill(bg vt.Color) {
	if c.rect.W <= 0 || c.rect.H <= 0 {
		return
	}
	c.scr.FillRect(c.rect, ' ', c.pal.Text, bg, 0)
}

func (c canvas) fillRect(x, y, w, h int, ch rune, fg, bg vt.Color, attrs vt.Attr) {
	sc := c.sub(x, y, w, h)
	if sc.rect.W <= 0 || sc.rect.H <= 0 {
		return
	}
	sc.scr.FillRect(sc.rect, ch, fg, bg, attrs)
}

func (c canvas) cell(x, y int, r rune, fg, bg vt.Color, attrs vt.Attr) {
	if x < 0 || y < 0 || x >= c.rect.W || y >= c.rect.H {
		return
	}
	rw := runewidth.RuneWidth(r)
	if rw < 1 {
		rw = 1
	}
	if x+rw > c.rect.W {
		return
	}
	c.scr.SetCell(c.rect.X+x, c.rect.Y+y, vt.Cell{Rune: r, FG: fg, BG: bg, Attrs: attrs, Width: uint8(rw)})
	if rw == 2 {
		c.scr.SetCell(c.rect.X+x+1, c.rect.Y+y, vt.Cell{Rune: 0, FG: fg, BG: bg, Attrs: attrs, Width: 0})
	}
}

func (c canvas) text(x, y, maxW int, s string, fg, bg vt.Color, attrs vt.Attr) int {
	if y < 0 || y >= c.rect.H || maxW <= 0 || x >= c.rect.W {
		return x
	}
	limit := min(x+maxW, c.rect.W)
	cx := x
	for _, r := range s {
		if r == '\n' || r == '\r' {
			break
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			continue
		}
		if cx+rw > limit {
			break
		}
		if cx >= 0 {
			c.scr.SetCell(c.rect.X+cx, c.rect.Y+y, vt.Cell{Rune: r, FG: fg, BG: bg, Attrs: attrs, Width: uint8(rw)})
			if rw == 2 && cx+1 < limit {
				c.scr.SetCell(c.rect.X+cx+1, c.rect.Y+y, vt.Cell{Rune: 0, FG: fg, BG: bg, Attrs: attrs, Width: 0})
			}
		}
		cx += rw
	}
	return cx
}

func (c canvas) trunc(x, y, maxW int, s string, fg, bg vt.Color, attrs vt.Attr) int {
	if y < 0 || y >= c.rect.H || maxW <= 0 || x >= c.rect.W {
		return x
	}
	avail := min(maxW, c.rect.W-x)
	if avail <= 0 {
		return x
	}
	return c.text(x, y, avail, truncStr(s, avail), fg, bg, attrs)
}

func (c canvas) rightText(y, rightPad int, s string, fg, bg vt.Color, attrs vt.Attr) int {
	avail := c.rect.W - rightPad
	if avail <= 0 || y < 0 || y >= c.rect.H {
		return 0
	}
	t := truncStr(s, avail)
	w := runewidth.StringWidth(t)
	x := max(0, avail-w)
	return c.text(x, y, avail-x, t, fg, bg, attrs)
}

func (c canvas) badge(x, y, maxW int, label string, fg, bg vt.Color, bold bool) int {
	if maxW <= 0 || x >= c.rect.W || y < 0 || y >= c.rect.H {
		return x
	}
	pill := " " + label + " "
	avail := min(maxW, c.rect.W-x)
	if runewidth.StringWidth(pill) > avail {
		if avail < 3 {
			return x
		}
		pill = " " + truncStr(label, avail-2) + " "
	}
	var attrs vt.Attr
	if bold {
		attrs = vt.AttrBold
	}
	return c.text(x, y, avail, pill, fg, bg, attrs)
}

func (c canvas) hline(x, y, w int, ch rune, fg, bg vt.Color) {
	if y < 0 || y >= c.rect.H || w <= 0 {
		return
	}
	x0 := max(x, 0)
	x1 := min(x+w, c.rect.W)
	for px := x0; px < x1; px++ {
		c.scr.SetCell(c.rect.X+px, c.rect.Y+y, vt.Cell{Rune: ch, FG: fg, BG: bg, Width: 1})
	}
}

func (c canvas) vline(x, y, h int, ch rune, fg, bg vt.Color) {
	if x < 0 || x >= c.rect.W || h <= 0 {
		return
	}
	y0 := max(y, 0)
	y1 := min(y+h, c.rect.H)
	for py := y0; py < y1; py++ {
		c.scr.SetCell(c.rect.X+x, c.rect.Y+py, vt.Cell{Rune: ch, FG: fg, BG: bg, Width: 1})
	}
}

func (c canvas) drawBoxRunes(x, y, w, h int, tl, tr, bl, br, hz, vtR rune, borderFG, fillBG vt.Color, fill bool) {
	if w < 2 || h < 2 {
		return
	}
	if fill {
		c.fillRect(x, y, w, h, ' ', c.pal.Text, fillBG, 0)
	}
	c.cell(x, y, tl, borderFG, fillBG, 0)
	c.cell(x+w-1, y, tr, borderFG, fillBG, 0)
	c.cell(x, y+h-1, bl, borderFG, fillBG, 0)
	c.cell(x+w-1, y+h-1, br, borderFG, fillBG, 0)
	c.hline(x+1, y, w-2, hz, borderFG, fillBG)
	c.hline(x+1, y+h-1, w-2, hz, borderFG, fillBG)
	c.vline(x, y+1, h-2, vtR, borderFG, fillBG)
	c.vline(x+w-1, y+1, h-2, vtR, borderFG, fillBG)
}

func (c canvas) box(x, y, w, h int, borderFG, fillBG vt.Color, fill bool) {
	c.drawBoxRunes(x, y, w, h, '╭', '╮', '╰', '╯', '─', '│', borderFG, fillBG, fill)
}

func (c canvas) sharpBox(x, y, w, h int, borderFG, fillBG vt.Color, fill bool) {
	c.drawBoxRunes(x, y, w, h, '┌', '┐', '└', '┘', '─', '│', borderFG, fillBG, fill)
}

func (c canvas) doubleBox(x, y, w, h int, borderFG, fillBG vt.Color, fill bool) {
	c.drawBoxRunes(x, y, w, h, '╔', '╗', '╚', '╝', '═', '║', borderFG, fillBG, fill)
}

func (c canvas) heavyBox(x, y, w, h int, borderFG, fillBG vt.Color, fill bool) {
	c.drawBoxRunes(x, y, w, h, '┏', '┓', '┗', '┛', '━', '┃', borderFG, fillBG, fill)
}

func (c canvas) asciiBox(x, y, w, h int, borderFG, fillBG vt.Color, fill bool) {
	c.drawBoxRunes(x, y, w, h, '+', '+', '+', '+', '-', '|', borderFG, fillBG, fill)
}

func (c canvas) mixedHeaderBox(x, y, w, h int, title string, headFG, bodyFG, fillBG vt.Color) {
	if w < 4 || h < 4 {
		c.sharpBox(x, y, w, h, headFG, fillBG, true)
		return
	}
	c.fillRect(x, y, w, h, ' ', c.pal.Text, fillBG, 0)
	c.cell(x, y, '┏', headFG, fillBG, 0)
	c.cell(x+w-1, y, '┓', headFG, fillBG, 0)
	c.hline(x+1, y, w-2, '━', headFG, fillBG)
	c.cell(x, y+1, '┃', headFG, fillBG, 0)
	c.cell(x+w-1, y+1, '┃', headFG, fillBG, 0)
	c.trunc(x+2, y+1, w-4, title, c.pal.Text, fillBG, vt.AttrBold)
	c.cell(x, y+2, '┡', headFG, fillBG, 0)
	c.cell(x+w-1, y+2, '┩', headFG, fillBG, 0)
	c.hline(x+1, y+2, w-2, '━', headFG, fillBG)
	c.vline(x, y+3, h-4, '│', bodyFG, fillBG)
	c.vline(x+w-1, y+3, h-4, '│', bodyFG, fillBG)
	c.cell(x, y+h-1, '└', bodyFG, fillBG, 0)
	c.cell(x+w-1, y+h-1, '┘', bodyFG, fillBG, 0)
	c.hline(x+1, y+h-1, w-2, '─', bodyFG, fillBG)
}

func (c canvas) drawLabeledRule(x, y, w int, label string, lineFG, labelFG, bg vt.Color) {
	if w <= 0 || y < 0 || y >= c.rect.H {
		return
	}
	c.hline(x, y, w, '─', lineFG, bg)
	if w > 6 && label != "" {
		c.trunc(x+2, y, w-4, " "+label+" ", labelFG, bg, vt.AttrBold)
	}
}

func (c canvas) drawSparkline(x, y, w int, vals []int, maxVal int, fg, bg vt.Color) {
	if w <= 0 || len(vals) == 0 || maxVal <= 0 {
		return
	}
	blocks := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	start := max(0, len(vals)-w)
	cx := x
	for i := start; i < len(vals) && cx < x+w; i++ {
		idx := vals[i] * (len(blocks) - 1) / maxVal
		idx = clamp(idx, 0, len(blocks)-1)
		c.cell(cx, y, blocks[idx], fg, bg, 0)
		cx++
	}
}

func (c canvas) drawBrailleSpark(x, y, w int, vals []int, maxVal int, fg, bg vt.Color) {
	if w <= 0 || len(vals) == 0 || maxVal <= 0 {
		return
	}
	leftBits := [5]rune{0, 0x40, 0x44, 0x46, 0x47}
	rightBits := [5]rune{0, 0x80, 0xA0, 0xB0, 0xB8}
	need := w * 2
	start := max(0, len(vals)-need)
	cx := x
	for i := start; i < len(vals) && cx < x+w; i += 2 {
		lv := clamp(vals[i]*4/maxVal, 0, 4)
		rv := 0
		if i+1 < len(vals) {
			rv = clamp(vals[i+1]*4/maxVal, 0, 4)
		}
		ch := rune(0x2800) | leftBits[lv] | rightBits[rv]
		c.cell(cx, y, ch, fg, bg, 0)
		cx++
	}
}

func (c canvas) drawSubCellBar(x, y, w int, ratio float64, ascii bool, fillFG, emptyFG, bg vt.Color) {
	if w <= 0 || y < 0 || y >= c.rect.H {
		return
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	if ascii {
		filled := int(ratio*float64(w) + 0.5)
		for i := range w {
			if i < filled {
				c.cell(x+i, y, '#', fillFG, bg, 0)
			} else {
				c.cell(x+i, y, '-', emptyFG, bg, 0)
			}
		}
		return
	}
	blocks := []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}
	totalEighths := int(ratio*float64(w*8) + 0.5)
	for i := range w {
		rem := totalEighths - i*8
		if rem >= 8 {
			c.cell(x+i, y, '█', fillFG, bg, 0)
		} else if rem > 0 {
			c.cell(x+i, y, blocks[rem], fillFG, bg, 0)
		} else {
			c.cell(x+i, y, '░', emptyFG, bg, 0)
		}
	}
}

func (c canvas) cursor(x, y int) {
	if !c.live || x < 0 || y < 0 || x >= c.rect.W || y >= c.rect.H {
		return
	}
	c.scr.SetCursor(c.rect.X+x, c.rect.Y+y, true)
}

func (c canvas) focusFG() vt.Color {
	if c.live {
		return c.pal.Focus
	}
	return c.pal.Accent
}

func (c canvas) focusBG() vt.Color {
	if c.live {
		return c.pal.FocusBg
	}
	return c.pal.SurfaceHi
}

func (c canvas) focusBorder() vt.Color {
	if c.live {
		return c.pal.Focus
	}
	return c.pal.Border
}

func (c canvas) drawBar(x, y, w int, ratio float64, fillFG, emptyFG, bg vt.Color) {
	if w <= 0 || y < 0 || y >= c.rect.H {
		return
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio*float64(w) + 0.5)
	for i := range w {
		if i < filled {
			c.cell(x+i, y, '█', fillFG, bg, 0)
		} else {
			c.cell(x+i, y, '░', emptyFG, bg, 0)
		}
	}
}

func (c canvas) drawHintRow(y int, hints []proto.Hint, bg vt.Color) {
	if y < 0 || y >= c.rect.H || c.rect.W <= 0 {
		return
	}
	c.fillRect(0, y, c.rect.W, 1, ' ', c.pal.TextDim, bg, 0)
	x := 1
	for i, h := range hints {
		if x >= c.rect.W-2 {
			break
		}
		if i > 0 {
			x = c.text(x, y, c.rect.W-x, "  ", c.pal.Muted, bg, 0)
		}
		kw := runewidth.StringWidth(h.Key)
		lw := runewidth.StringWidth(h.Label)
		if x+kw+1+lw > c.rect.W-1 && i > 0 {
			break
		}
		x = c.text(x, y, c.rect.W-x, h.Key, c.pal.Text, bg, vt.AttrBold)
		x = c.text(x, y, c.rect.W-x, " "+h.Label, c.pal.TextDim, bg, 0)
	}
}

func drawInputField(c canvas, x, y, w int, buf *textedit.Buffer, placeholder string, focused bool, bg vt.Color) {
	if w <= 0 || y < 0 || y >= c.h() {
		return
	}
	pal := c.palette()
	c.fillRect(x, y, w, 1, ' ', pal.Text, bg, 0)
	val := buf.String()
	if val == "" {
		c.trunc(x, y, w, placeholder, pal.Muted, bg, vt.AttrItalic)
		if focused {
			c.cursor(x, y)
		}
		return
	}
	runes := []rune(val)
	cur := clamp(buf.Cursor(), 0, len(runes))
	// Compute visible slice so cursor is always inside [0, w-1].
	start := 0
	for start < cur {
		if runewidth.StringWidth(string(runes[start:cur])) < w {
			break
		}
		start++
	}
	vis := string(runes[start:])
	c.text(x, y, w, vis, pal.Text, bg, 0)
	if focused {
		cx := x + runewidth.StringWidth(string(runes[start:cur]))
		if cx >= x+w {
			cx = x + w - 1
		}
		c.cursor(cx, y)
	}
}

func truncStr(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	return runewidth.Truncate(s, maxW, "…")
}

func wrapLines(text string, width int) []string {
	if width <= 1 {
		return []string{truncStr(text, max(1, width))}
	}
	var out []string
	for para := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(para)
		line := ""
		lineW := 0
		for _, word := range words {
			ww := runewidth.StringWidth(word)
			if line == "" {
				if ww > width {
					out = append(out, truncStr(word, width))
				} else {
					line = word
					lineW = ww
				}
				continue
			}
			if lineW+1+ww <= width {
				line += " " + word
				lineW += 1 + ww
			} else {
				out = append(out, line)
				if ww > width {
					out = append(out, truncStr(word, width))
					line = ""
					lineW = 0
				} else {
					line = word
					lineW = ww
				}
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func scrollWindow(selected, total, height int) (int, int) {
	if total <= 0 || height <= 0 {
		return 0, 0
	}
	if total <= height {
		return 0, total
	}
	start := selected - height/2
	if start < 0 {
		start = 0
	}
	if start+height > total {
		start = total - height
	}
	return start, start + height
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func blendRGB(a, b vt.Color, t float64) vt.Color {
	if !a.IsRGB() || !b.IsRGB() {
		return a
	}
	ar, ag, ab := a.Components()
	br, bg, bb := b.Components()
	lerp := func(x, y uint8) uint8 {
		v := float64(x) + (float64(y)-float64(x))*t
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return vt.RGB(lerp(ar, br), lerp(ag, bg), lerp(ab, bb))
}
