package whatsnew

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/keybind"
	"bright/internal/page/value"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	relHead = 4 // lines above the first section
	relFoot = 4 // a blank line, two about the row, and the keys
)

func fits(w, h int) bool { return w >= 40 && h >= relHead+relFoot+3 }

// relColumns are the edges that the rows of every section share. detail is left out when it
// has no width.
type relColumns struct {
	mark, title, sign, value, detail int
	titleW, valueW, detailW, w       int
}

func relColumnsFor(x, w int) relColumns {
	inner := w - 6 - render.StarGutterWidth - 2
	c := relColumns{mark: x + 3 + render.StarGutterWidth, w: inner}
	c.title = c.mark + 2
	c.valueW = min(52, inner*52/100)
	if inner >= 116 {
		c.detailW = inner - 44 - 52 - 5
	}
	c.titleW = inner - c.valueW - 3
	if c.detailW > 0 {
		c.titleW = 44
	}
	c.sign = c.title + c.titleW + 1
	c.value = c.sign + 2
	c.detail = c.value + c.valueW + 2
	return c
}

func whatLook(what string, pal render.Palette) (rune, vt.Color) {
	switch what {
	case domain.ReleaseChanged:
		return '~', pal.Amber
	case domain.ReleaseRemoved:
		return '−', pal.Muted
	}
	return '+', pal.Emerald
}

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
			drawSection(c, rows, i, cols.mark, y)
			y++
		}
		v.drawRow(c, s, cols, rows[i], i, y, i == cur, win)
		y++
		drawn++
	}
	if note := v.notCompared(s, win); note != "" && y+1 < bottom {
		c.Screen.DrawTruncated(cols.mark, y+1, cols.w, note, pal.Muted, pal.Bg, 0)
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+2, v.cursor.Top(), drawn, len(rows), pal, pal.Bg)
	if len(rows) == 0 {
		return
	}
	about, keys := v.aboutRow(s, rows[cur], win)
	leave := " · esc all releases"
	if opened {
		about, keys, leave = "", "j k next and previous · w works · b broken · u new again · S its setting", " · esc release"
	}
	lines := wrapRich(about, w)
	for i, line := range lines[:min(2, len(lines))] {
		c.Screen.DrawRichText(x, bottom+1+i, w, line, pal.TextDim, pal.Bg, pal)
	}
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
		return "Its keys, settings and actions show here once this window is updated"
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
		c.Screen.DrawRichText(at, y, right-at, summary, pal.Text, pal.Bg, pal)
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

func (v *releaseView) drawRow(c page.Canvas, s page.Snapshot, cols relColumns, row releaseRow, i, y int, selected bool, win window) {
	pal, bg, x := c.Palette, c.Palette.Bg, c.Area.X+3
	if selected && c.Live {
		bg = pal.FocusBg
		c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: c.Area.W - 4, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 1, Y: y, W: c.Area.W - 4, H: 1}, Scope: "page", Kind: "row", ID: row.rec.ID, Index: i})
	c.Screen.DrawStarGutter(x, y, row.has && s.Starred(row.rec), bg, pal)
	text := func(at, width int, words string, fg vt.Color, attr vt.Attr) int {
		if width <= 0 || words == "" {
			return at
		}
		return c.Screen.DrawTruncated(at, y, width, words, fg, bg, attr)
	}
	if row.section == secChanges {
		_, word, col := win.look(row.rec, pal)
		stateW := runewidth.StringWidth(word)
		c.Screen.SetCell(cols.mark, y, vt.Cell{Rune: '·', FG: pal.Muted, BG: bg, Width: 1})
		text(cols.title, cols.w-stateW-2, row.rec.Title(), pal.Text, 0)
		text(cols.title+cols.w-stateW, stateW, word, col, 0)
		return
	}
	mark, col := whatLook(row.item.What, pal)
	c.Screen.SetCell(cols.mark, y, vt.Cell{Rune: mark, FG: col, BG: bg, Width: 1})
	title, was := cmp.Or(row.item.Now.Title, row.item.Now.ID), ""
	if gone(row) {
		text(cols.title, cols.titleW, title, pal.Muted, 0)
		words := "gone"
		if row.item.Now.Key != "" {
			words = "was " + row.item.Now.Key
		}
		text(cols.value+1, cols.valueW-1, words, pal.Muted, 0)
		text(cols.detail, cols.detailW, row.item.Now.ID, pal.Muted, 0)
		return
	}
	text(cols.title, cols.titleW, title, pal.Text, 0)
	if row.differs {
		c.Screen.SetCell(cols.sign, y, vt.Cell{Rune: '≠', FG: pal.Amber, BG: bg, Width: 1})
	}
	detail := row.item.Now.ID
	switch row.section {
	case secSettings:
		st := value.Style{BG: bg, Palette: pal, Marked: -1}
		if selected {
			st.Marked = v.marked
		}
		value.Draw(c.Screen, cols.value, y, cols.valueW, value.Shown(s, row.view), st)
		if row.item.Was != nil {
			detail = "default was " + cmp.Or(domain.FormatValue(row.item.Was.Value), "empty")
		}
	case secKeys, secActions:
		if row.item.Was != nil {
			was = changedKey(row.item)
		}
		if row.section == secKeys {
			detail = row.rec.StringProp("action")
		}
		if !row.has {
			text(cols.value+1, cols.valueW-1, "no key", pal.Muted, 0)
			break
		}
		fg, words := pal.Accent, row.rec.StringProp("key")
		if !keybind.On(row.rec) {
			fg, words = pal.Muted, words+" (off)"
		}
		at := text(cols.value+1, cols.valueW-1, words, fg, vt.AttrBold)
		if mode := row.rec.StringProp("mode"); mode != "normal" {
			was = strings.TrimPrefix(was+" · "+mode, " · ")
		}
		text(at+2, cols.value+cols.valueW-at-2, was, pal.Muted, 0)
	case secNouns:
		text(cols.value+1, cols.valueW-1, fmt.Sprintf("%d stored", s.Count(row.item.Now.ID)), pal.TextDim, 0)
	}
	text(cols.detail, cols.detailW, detail, pal.Muted, 0)
}

// changedKey says what a release changed about a binding.
func changedKey(it domain.ReleaseItem) string {
	switch {
	case it.Was.Key != it.Now.Key:
		return "was " + it.Was.Key
	case it.Was.Mode != it.Now.Mode:
		return "mode was " + it.Was.Mode
	case it.Was.Action != it.Now.Action:
		return "was for " + it.Was.Action
	case it.Was.When == "":
		return "now only when " + it.Now.When
	case it.Now.When == "":
		return "was only when " + it.Was.When
	}
	return "when was " + it.Was.When
}

// aboutRow is what the row under the cursor is, and the keys that work on it.
func (v *releaseView) aboutRow(s page.Snapshot, row releaseRow, win window) (about, keys string) {
	id := row.item.Now.ID
	if row.section == secChanges {
		if win.newer(v.version) {
			return said(s, row.rec, cmp.Or(row.rec.StringProp("expect"), row.rec.StringProp("look"))), "enter how to try it · t updates this window"
		}
		return said(s, row.rec, cmp.Or(row.rec.StringProp("expect"), row.rec.StringProp("look"), "Where: "+row.rec.StringProp("where"))), "enter how to try it · t take me there · w works · b broken"
	}
	if gone(row) {
		return id + " is not in Bright any more", "j k rows"
	}
	switch row.section {
	case secSettings:
		about = id + " · " + row.rec.StringProp("description")
		if row.item.Was != nil {
			about = "The default was " + cmp.Or(domain.FormatValue(row.item.Was.Value), "empty") + ". " + about
		}
		switch {
		case v.inPlace(row):
			keys = "h l choices · space sets · enter Config"
			if v.marked >= 0 && v.marked != row.view.At() {
				keys = "h l choices · space or enter sets " + row.view.Choices[v.marked]
			}
		case row.view.Kind == domain.ValueFree:
			keys = "enter changes it · S Config"
		default:
			keys = "enter picks · S Config"
		}
	case secKeys, secActions:
		about = id
		if row.has {
			about = row.rec.StringProp("action")
			if when := row.rec.StringProp("when"); when != "" {
				about += " · when " + when
			}
		}
		if h, ok := releasesOn(s); ok && row.differs {
			if def, ok := h.Default(row.rec.Ref()); ok {
				about = "Bright comes with " + def.Key + " for this. " + about
			}
		}
		if row.action.Description != "" {
			about += " · " + row.action.Description
		}
		keys = "b give it a key · r run · enter its noun"
		if row.has {
			keys = "b other key · space on/off · r run · enter Config"
		}
	case secPages:
		about, keys = "Page "+id, "enter goes there"
	case secNouns:
		about, keys = row.rec.StringProp("description"), "enter opens it on Nouns"
	}
	return about, keys
}
