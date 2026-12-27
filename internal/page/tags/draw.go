package tags

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/value"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	top    = 3 // first row of the list of tags
	countW = 5
	rowsAt = 5 // first row of the fields
)

type layout struct {
	single      bool // room for one side only
	listW, x, w int
}

func (p *Page) layout() layout {
	w := p.lastW
	switch {
	case w >= 150:
		return layout{listW: 52, x: 57, w: w - 59}
	case w >= 100:
		return layout{listW: 38, x: 43, w: w - 45}
	case w >= 76:
		return layout{listW: 24, x: 29, w: w - 31}
	}
	return layout{single: true, listW: w - 4, x: 2, w: w - 4}
}

func (p *Page) roomy() bool    { return p.lastW >= 32 && p.lastH >= 12 }
func (p *Page) listRows() int  { return max(1, p.lastH-top-2) }
func (p *Page) fieldRows() int { return max(1, p.lastH-rowsAt-3) }

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	r, pal := c.Area, c.Palette
	if !p.roomy() {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Tags needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	row, ok := p.chosen()
	if !ok {
		text := "No tags yet. n makes one, or type #word in a task."
		if strings.TrimSpace(p.search.Text()) != "" {
			text = "No tag matches your search."
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1, r.W-4, text, pal.Muted, pal.Bg, 0)
		return
	}
	lay := p.layout()
	if !lay.single || p.side == sideTags {
		p.drawTags(c, lay)
	}
	if !lay.single || p.side == sideFields {
		p.drawPart(c, lay, row)
	}
	c.Screen.DrawTruncated(r.X+2, r.Y+p.lastH-1, r.W-4, p.hint(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hint() string {
	if p.side == sideTags {
		return "j/k tag · enter what it does · tab part · s fill in for a noun · n new tag · / search"
	}
	return "j/k field · enter change · space on/off · x clear · tab part · s another noun · esc tags"
}

// rowStyle paints the row under the cursor. Only the side that has the focus shows it in the
// colour of the focus.
func rowStyle(c page.Canvas, x, y, w int, cursor, focused bool) (vt.Color, vt.Attr) {
	pal := c.Palette
	if !cursor {
		return pal.Bg, 0
	}
	bg := pal.SurfaceHi
	if focused && c.Live {
		bg = pal.FocusBg
	}
	c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
	if focused && c.Live {
		c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	return bg, vt.AttrBold
}

func (p *Page) drawTags(c page.Canvas, lay layout) {
	r, pal := c.Area, c.Palette
	x, w := r.X+2, lay.listW
	end := c.Screen.DrawText(x+1, r.Y+1, w, "Tags", pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+2, r.Y+1, x+w-end-2, countOf(len(p.rows), "tag", "tags"), pal.Muted, pal.Bg, 0)
	nameW := 0
	for _, row := range p.rows {
		nameW = max(nameW, runewidth.StringWidth(row.title())+1)
	}
	nameW = min(nameW, 18, w-countW-7)
	cur, from, drawn := p.tags.At(len(p.rows)), p.tags.Top(), 0
	for i := from; i < len(p.rows) && drawn < p.listRows(); i++ {
		row, y := p.rows[i], r.Y+top+drawn
		bg, attr := rowStyle(c, x, y, w, i == cur, p.side == sideTags)
		star := "  "
		if row.record().BoolProp("starred") {
			star = "★ "
		}
		c.Screen.DrawText(x+1, y, 2, star, pal.Gold, bg, 0)
		c.Screen.DrawTruncated(x+3, y, nameW, "#"+row.title(), pal.SemanticColor(row.color()), bg, attr)
		if room := w - 3 - nameW - 1 - countW - 1; room >= 6 {
			c.Screen.DrawTruncated(x+3+nameW+1, y, room, row.does(), pal.TextDim, bg, 0)
		}
		if row.count() > 0 {
			c.Screen.DrawText(x+w-countW, y, countW, fmt.Sprintf("%*d", countW, row.count()), pal.Muted, bg, 0)
		}
		c.Screen.MarkRecord(row.record(), render.Rect{X: x, Y: y, W: w, H: 1})
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "tag", ID: row.title(), Index: i})
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, from, drawn, len(p.rows), pal, pal.Bg)
}

func (p *Page) drawPart(c page.Canvas, lay layout, row tagRow) {
	r, pal := c.Area, c.Palette
	x, w := r.X+lay.x, lay.w
	end := c.Screen.DrawTruncated(x+1, r.Y+1, w-1, "#"+row.title(), pal.SemanticColor(row.color()), pal.Bg, vt.AttrBold)
	about := row.record().StringProp("description")
	if about == "" {
		about = row.does()
	}
	if room := x + w - end - 2; room > 8 {
		c.Screen.DrawTruncated(end+2, r.Y+1, room, about, pal.Muted, pal.Bg, 0)
	}
	p.drawParts(c, x+1, r.Y+3, w-1)

	labelW := 0
	for _, f := range p.shown {
		labelW = max(labelW, runewidth.StringWidth(f.label()))
	}
	labelW = min(labelW, 26, max(8, w/3))
	cur, from, drawn := p.fields.At(len(p.shown)), p.fields.Top(), 0
	for i := from; i < len(p.shown) && drawn < p.fieldRows(); i++ {
		f, y := p.shown[i], r.Y+rowsAt+drawn
		bg, _ := rowStyle(c, x, y, w, i == cur && p.side == sideFields, true)
		col, attr := pal.TextDim, vt.Attr(0)
		if f.filled() {
			col, attr = pal.Text, vt.AttrBold
		}
		c.Screen.DrawTruncated(x+2, y, labelW, f.label(), col, bg, attr)
		p.drawValue(c, x+2+labelW+2, y, w-labelW-5, f, bg)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "field", ID: f.name(), Index: i})
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, from, drawn, len(p.shown), pal, pal.Bg)
	if f, ok := p.field(); ok && p.side == sideFields {
		c.Screen.DrawTruncated(x+2, r.Y+p.lastH-2, w-2, f.help(), pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawValue(c page.Canvas, x, y, w int, f field, bg vt.Color) {
	pal := c.Palette
	if text := f.summary(); text != "" {
		c.Screen.DrawTruncated(x+1, y, w-1, text, pal.Accent, bg, vt.AttrBold)
		return
	}
	if f.filled() || p.at == itself() && f.isSwitch() {
		value.Draw(c.Screen, x, y, w, f.value(), value.Style{BG: bg, Palette: pal, Marked: -1})
		return
	}
	_, goesIn := value.Text(f.value())
	if f.isNested() {
		goesIn = "nothing yet"
	}
	c.Screen.DrawTruncated(x+1, y, w-1, "—  "+goesIn, pal.Muted, bg, 0)
}

// drawParts keeps the chosen part in sight when they do not all fit.
func (p *Page) drawParts(c page.Canvas, x, y, w int) {
	pal, first, need := c.Palette, 0, 0
	at := 0
	for i, part := range p.parts {
		if part.key() == p.at.key() {
			at = i
		}
	}
	for i := at; i >= 0; i-- {
		if need += runewidth.StringWidth(p.parts[i].title()) + 3; need > w-2 {
			break
		}
		first = i
	}
	right := x + w
	for i := first; i < len(p.parts); i++ {
		part := p.parts[i]
		width := runewidth.StringWidth(part.title()) + 2
		if x+width > right {
			c.Screen.DrawText(right-1, y, 1, "…", pal.Muted, pal.Bg, 0)
			return
		}
		fg, bg := pal.TextDim, pal.Surface
		switch {
		case i == at:
			fg, bg = pal.Bg, pal.Accent
		case part.of(domain.TagMade):
			fg = pal.Emerald
		}
		c.Screen.DrawBadge(x, y, right+1, part.title(), fg, bg, i == at)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: width, H: 1}, Scope: "page", Kind: "part", Index: i})
		x += width + 1
	}
}
