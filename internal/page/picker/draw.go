package picker

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, box.W-4, box.Y+1
	footerY := box.Y + box.H - 2

	filtered := p.filtered(s)
	title := fmt.Sprintf("%s  (%d / %d)", p.title, len(filtered), len(p.items))
	titleLines := render.Wrap(title, max(iw-14, 16))
	if len(titleLines) > 2 {
		titleLines = titleLines[:2]
	}
	for _, tl := range titleLines {
		sc.DrawText(x, y, iw, tl, pal.Accent, pal.Surface, vt.AttrBold)
		y++
	}
	y = notice.Draw(sc, x, y, iw, p.notice, p.noticeTone, pal)
	DrawFilterBarRich(sc, x, y, iw, "INSERT", p.insert, p.buf, p.filterMode(s), len(filtered), len(p.items), s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), FilterModeKey(s, p.insert), pal)
	y += 2

	previewH := 0
	if box.H >= 15 && len(filtered) > 0 {
		previewH = 4
	}
	maxRows := max(1, footerY-y-previewH)
	view := p.rows
	view.Settle(len(filtered), maxRows)
	cur := view.At(len(filtered))
	start := view.Top()
	if len(filtered) == 0 {
		msg := "No matching items."
		if len(p.createKinds) > 0 {
			msg = CreateEmptyHint(msg, p.createKinds, p.buf.String())
		}
		sc.DrawTruncated(x+1, y, iw-2, msg, pal.Muted, pal.Surface, vt.AttrItalic)
	}
	match, marked := p.matcher(s), searchbox.Highlights(s)
	rendered := 0
	hit := func(r render.Rect, kind, id string, i int) {
		sc.AddHit(render.HitZone{Rect: r, Scope: "modal", Kind: kind, ID: id, Index: i})
	}
	for i := start; i < len(filtered) && i < start+maxRows; i++ {
		it := filtered[i]
		rendered++
		bg := pal.Surface
		if i == cur {
			bg = pal.FocusBg
			sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
			sc.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		hit(render.Rect{X: x, Y: y, W: iw, H: 1}, "item", it.ID, i)
		col := pal.SemanticColor(it.Color)
		lx := x + 2
		if it.Badge != "" {
			lx = sc.DrawText(lx, y, 16, it.Badge+" ", col, bg, vt.AttrBold)
		}
		detailW := 0
		if it.Detail != "" {
			detailW = min(36, iw/3)
		}
		lblW := max(iw-(lx-x)-detailW-1, 10)
		searchbox.DrawHighlighted(sc, lx, y, lblW, it.Label, pal.Text, bg, vt.AttrBold, match.Spans(it.Label), pal, marked)
		if detailW > 0 {
			searchbox.DrawHighlighted(sc, x+iw-detailW, y, detailW, it.Detail, pal.Muted, bg, 0, match.LiteralSpans(it.Detail), pal, marked)
		}
		y++
	}
	sc.DrawScrollBadge(x+iw, box.Y+1, start, rendered, len(filtered), pal, pal.Surface)
	if previewH > 0 {
		it := filtered[cur]
		head := "SELECTED"
		if it.Badge != "" {
			head = it.Badge
		}
		var plines []string
		plines = append(plines, render.Wrap(it.Label, iw)...)
		if it.Detail != "" {
			plines = append(plines, render.Wrap(it.Detail, iw)...)
		}
		sc.DrawModalPreview(x, footerY-previewH, iw, previewH, head, plines, pal)
	}
	sc.DrawTruncated(x, footerY, iw, StartLabel(p.startMode, p.insert)+p.footer(s), pal.Muted, pal.Surface, 0)
	_, canEdit := p.crud.Target(p.createKinds, p.currentID(s))
	crud.Draw(sc, box, pal, p.crud.NewKind(p.createKinds), canEdit, p.insert, func(r render.Rect, zone string) { hit(r, zone, "", 0) })
}

// StartLabel is the part of a footer that names the starting mode and the key that changes it.
func StartLabel(mode string, insert bool) string {
	if mode == "" {
		return ""
	}
	return map[bool]string{true: "alt+s", false: "S"}[insert] + " start:" + mode + " · "
}

func (p *Page) footer(s page.Snapshot) string {
	mode := "picker"
	if p.insert {
		mode = "insert"
	}
	hint := crud.Hint{
		Insert:        p.insert,
		CanDrill:      p.canDrill,
		HasParent:     p.hasParent,
		EnterLabel:    p.enterLabel,
		FilterModeKey: page.KeyForMode(s, "ui.filter_mode.cycle", mode),
	}
	for _, k := range p.rowKeys {
		hint.RowKeys = append(hint.RowKeys, k.Key+" "+k.Label)
	}
	return hint.Text() + CreateFooterSuffix(p.createKinds, p.insert)
}
