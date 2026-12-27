package whatsnew

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/page/value"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	relHead = 4 // lines above the first section
	relFoot = 4 // a blank line, two about the row, and the keys
)

func fits(w, h int) bool { return w >= 40 && h >= relHead+relFoot+3 }

// draw shows the release. While one of its changes is open, that one has the keys.
func (v *releaseView) draw(c page.Canvas, s page.Snapshot, opened bool) {
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "The release page needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	rows, win := v.rows(s), windowOf(s)
	x, w := r.X+3, r.W-6
	v.drawHead(c, s, rows, win)
	top, bottom, drawn := r.Y+relHead, r.Y+r.H-relFoot, 0
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: top, W: r.W, H: bottom - top}, Scope: "page", Kind: "region", ID: "list"})
	cols, cur, y := relColumnsFor(r.X, r.W), v.cursor.At(len(rows)), top
	for i := v.cursor.Top(); i < len(rows); i++ {
		height := sectionHeight(rows, i, i == v.cursor.Top())
		if y+height > bottom {
			break
		}
		if height > 1 {
			y += height - 2
			drawSection(c, rows, i, cols.Mark, y)
			y++
		}
		v.drawRow(c, s, cols, rows[i], i, y, i == cur)
		y++
		drawn++
	}
	if note := v.notCompared(s, win); note != "" && y+1 < bottom {
		c.Screen.DrawTruncated(cols.Mark, y+1, cols.W, note, pal.Muted, pal.Bg, 0)
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+2, v.cursor.Top(), drawn, len(rows), pal, pal.Bg)
	if len(rows) == 0 {
		return
	}
	about, keys := v.aboutRow(s, rows[cur], cols)
	leave := " · esc all releases"
	if opened {
		about, keys, leave = "", "j k next and previous · w works · b broken · u new again · S its setting", " · esc release"
	}
	DrawAbout(c, s, x, bottom+1, w, 2, about)
	c.Screen.DrawTruncated(x, bottom+3, w, keys+leave, pal.Muted, pal.Bg, 0)
}

// notCompared says why a release shows only its changes.
func (v *releaseView) notCompared(s page.Snapshot, win window) string {
	if h, ok := releasesOn(s); ok {
		if _, known := h.Release(v.version); known {
			return ""
		}
	}
	if win.newer(v.version) {
		return "Its keys, settings and actions show here once Bright is updated"
	}
	return "Keys, settings and actions were not compared for this release"
}

func (v *releaseView) drawHead(c page.Canvas, s page.Snapshot, rows []releaseRow, win window) {
	r, pal := c.Area, c.Palette
	x, y, right := r.X+3, r.Y+1, r.X+r.W-3
	date, summary := "", ""
	if len(rows) > 0 && rows[0].section == secChanges {
		date, summary = rows[0].rec.StringProp("releasedAt"), rows[0].rec.StringProp("release")
	}
	for _, side := range []struct { // from the right edge
		key  string
		step int
	}{{"K", -1}, {"J", 1}} {
		version := v.beside(s, side.step)
		if version == "" {
			continue
		}
		text := side.key + " " + version
		right -= len(text)
		c.Screen.DrawText(right, y, len(text), text, pal.Muted, pal.Bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: right, Y: y, W: len(text), H: 1}, Scope: "page", Kind: "beside", ID: version})
		right -= 3
	}
	col := pal.Cyan
	if win.newer(v.version) {
		col = pal.TextDim
	}
	at := c.Screen.DrawText(x, y, right-x, v.version, col, pal.Bg, vt.AttrBold) + 2
	if win.runs(v.version) {
		at = drawHere(c, at, y, right) + 1
	}
	at = c.Screen.DrawText(at, y, max(0, right-at), date, pal.Muted, pal.Bg, 0) + 2
	if at < right-8 {
		drawRich(c, s, at, y, right-at, summary, pal.Text, pal.Bg)
	}
	line := ""
	if h, ok := releasesOn(s); ok {
		if rel, ok := h.Release(v.version); ok {
			line = "since " + rel.Since
			if rel.Size() == 0 {
				line += ": no new or changed keys, settings, actions, pages or nouns"
			} else {
				line += " · + new  ~ changed  − gone · ≠ not default  " + value.DefaultSign + " default"
			}
		}
	}
	c.Screen.DrawTruncated(x, y+1, r.W-20, line, pal.Muted, pal.Bg, 0)
}

func drawSection(c page.Canvas, rows []releaseRow, i, x, y int) {
	n := 0
	for _, row := range rows {
		if row.section == rows[i].section {
			n++
		}
	}
	at := c.Screen.DrawText(x, y, 20, strings.ToUpper(rows[i].section), c.Palette.Cyan, c.Palette.Bg, vt.AttrBold)
	c.Screen.DrawText(at+2, y, 6, fmt.Sprint(n), c.Palette.Muted, c.Palette.Bg, 0)
}

func (v *releaseView) aboutRow(s page.Snapshot, row releaseRow, cols Columns) (about, keys string) {
	if row.section == secChanges {
		return AboutChange(s, row.rec)
	}
	return v.shelf.About(s, thingOf(row), cols)
}

func (v *releaseView) drawRow(c page.Canvas, s page.Snapshot, cols Columns, row releaseRow, i, y int, selected bool) {
	pal, bg, x := c.Palette, c.Palette.Bg, c.Area.X+3
	if selected && c.Live {
		bg = pal.FocusBg
		c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: c.Area.W - 4, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 1, Y: y, W: c.Area.W - 4, H: 1}, Scope: "page", Kind: "row", ID: row.rec.ID, Index: i})
	c.Screen.DrawStarGutter(x, y, row.has && s.Starred(row.rec), bg, pal)
	if row.section == secChanges {
		DrawChange(c, s, cols, row.rec, y, bg)
		return
	}
	v.shelf.Draw(c, s, cols, thingOf(row), y, bg, selected)
}
