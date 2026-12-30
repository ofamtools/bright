package picker

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/mattn/go-runewidth"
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
	hit := func(r render.Rect, kind, id string, i int) {
		sc.AddHit(render.HitZone{Rect: r, Scope: "modal", Kind: kind, ID: id, Index: i})
	}
	if len(filtered) == 0 {
		if q, ok := p.missingCreateQuery(s); ok {
			lbl := createKindLabel(p.createKinds)
			prompt := fmt.Sprintf("Create %s %q?", strings.ReplaceAll(lbl, "_", " "), render.Truncate(q, 32))
			sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
			sc.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
			hit(render.Rect{X: x, Y: y, W: iw, H: 1}, "create_missing", q, 0)
			lx := sc.DrawBadge(x+2, y, x+iw, "+ new", pal.Bg, pal.Emerald, true) + 1
			if lx < x+iw {
				sc.DrawTruncated(lx, y, x+iw-lx, prompt, pal.Text, pal.FocusBg, vt.AttrBold)
			}
			if maxRows >= 2 {
				msg := CreateEmptyHint("No matching items.", p.createKinds, p.buf.String())
				sc.DrawTruncated(x+1, y+1, iw-2, msg, pal.Muted, pal.Surface, vt.AttrItalic)
			} else if detailW := x + iw - lx - runewidth.StringWidth(prompt) - 2; detailW >= 18 {
				sc.DrawTruncated(x+iw-detailW, y, detailW, "No matching items", pal.Muted, pal.FocusBg, vt.AttrItalic)
			}
		} else {
			msg := "No matching items."
			if len(p.createKinds) > 0 {
				msg = CreateEmptyHint(msg, p.createKinds, p.buf.String())
			}
			sc.DrawTruncated(x+1, y, iw-2, msg, pal.Muted, pal.Surface, vt.AttrItalic)
		}
	}
	// Size label vs detail columns from visible content so paths/details use available width
	// instead of wasting dead empty space in the middle of the table.
	maxBadgeW, maxLblW, anyDetail := 0, 0, false
	for i := start; i < len(filtered) && i < start+maxRows; i++ {
		it := filtered[i]
		if it.Badge != "" {
			maxBadgeW = max(maxBadgeW, min(16, runewidth.StringWidth(it.Badge)))
		}
		maxLblW = max(maxLblW, runewidth.StringWidth(it.Label))
		if it.Detail != "" {
			anyDetail = true
		}
	}
	home, _ := os.UserHomeDir()
	match, marked := p.matcher(s), searchbox.Highlights(s)
	rendered := 0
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
		if maxBadgeW > 0 {
			if it.Badge != "" {
				badgeAttr := vt.AttrBold
				if it.Dim && i != cur {
					badgeAttr = 0
				}
				sc.DrawTruncated(lx, y, maxBadgeW, it.Badge, col, bg, badgeAttr)
			}
			lx += maxBadgeW + 1
		}
		avail := max(10, iw-(lx-x))
		lblW, detailW := avail, 0
		if anyDetail && it.Detail != "" && avail > 24 {
			badgeSpan := 0
			if maxBadgeW > 0 {
				badgeSpan = maxBadgeW + 1
			}
			capLbl := max(16, (iw-badgeSpan-2)*45/100)
			lblW = min(max(16, maxLblW+2), capLbl)
			detailW = max(0, avail-lblW-1)
		}
		lblFG, lblAttr := pal.Text, vt.AttrBold
		if it.Dim && i != cur {
			lblFG, lblAttr = pal.Muted, 0
		}
		searchbox.DrawHighlighted(sc, lx, y, lblW, it.Label, lblFG, bg, lblAttr, match.Spans(it.Label), pal, marked)
		if detailW > 0 {
			det := formatDetailPath(it.Detail, detailW, home)
			linkURI := detailLinkURI(it)
			detFG, detAttr := pal.Muted, vt.Attr(0)
			if linkURI != "" {
				detFG, detAttr = pal.Sky, vt.AttrUnderline
			}
			dx := x + iw - detailW
			endX := searchbox.DrawHighlighted(sc, dx, y, detailW, det, detFG, bg, detAttr, match.LiteralSpans(det), pal, marked)
			if linkURI != "" && endX > dx {
				sc.SetLinkRange(dx, endX, y, vt.Link{URI: linkURI})
			}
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
		detailStart := len(plines)
		if it.Detail != "" {
			plines = append(plines, render.Wrap(it.Detail, iw)...)
		}
		py := footerY - previewH
		sc.DrawModalPreview(x, py, iw, previewH, head, plines, pal)
		if linkURI := detailLinkURI(it); linkURI != "" && it.Detail != "" {
			for li := detailStart; li < len(plines) && li < previewH-1; li++ {
				rowY := py + 1 + li
				w := min(iw, runewidth.StringWidth(plines[li]))
				if w > 0 {
					sc.SetLinkRange(x, x+w, rowY, vt.Link{URI: linkURI})
				}
			}
		}
	}
	sc.DrawTruncated(x, footerY, iw, StartLabel(p.startMode, p.insert)+p.footer(s), pal.Muted, pal.Surface, 0)
	_, canEdit := p.crud.Target(p.createKinds, p.currentID(s))
	crud.Draw(sc, box, pal, p.crud.NewKind(p.createKinds), canEdit, p.insert, func(r render.Rect, zone string) { hit(r, zone, "", 0) })
}

// detailLinkURI returns a clickable OSC-8 terminal URI for it.Link or path/URL details.
func detailLinkURI(it Item) string {
	if s := strings.TrimSpace(it.Link); s != "" {
		return s
	}
	raw := strings.TrimSpace(it.Detail)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "file://") {
		if fields := strings.Fields(raw); len(fields) > 0 {
			return fields[0]
		}
		return raw
	}
	path := strings.TrimPrefix(raw, "@")
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			path = home + strings.TrimPrefix(path, "~")
		}
	}
	if strings.HasPrefix(path, "/") {
		return (&url.URL{Scheme: "file", Path: path}).String()
	}
	return ""
}

// formatDetailPath shortens long filesystem paths while preserving the trailing filename
// and parent directory so attachment and file rows remain distinguishable.
func formatDetailPath(detail string, width int, home string) string {
	if width <= 0 || runewidth.StringWidth(detail) <= width {
		return detail
	}
	prefix := ""
	p := detail
	if strings.HasPrefix(p, "@") {
		prefix, p = "@", p[1:]
	}
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~/") {
		return detail
	}
	if home != "" && strings.HasPrefix(p, home+"/") {
		p = "~" + strings.TrimPrefix(p, home)
	}
	full := prefix + p
	if runewidth.StringWidth(full) <= width {
		return full
	}
	head := prefix
	if strings.HasPrefix(p, "~/") {
		head += "~/…/"
	} else {
		head += "/…/"
	}
	avail := width - runewidth.StringWidth(head)
	if avail <= 2 {
		return runewidth.Truncate(full, width, "…")
	}
	// Preserve as many trailing path segments (filename, then parent dir) as fit.
	segs := strings.Split(strings.Trim(p, "/"), "/")
	tail := segs[len(segs)-1]
	for i := len(segs) - 2; i >= 0; i-- {
		cand := segs[i] + "/" + tail
		if runewidth.StringWidth(cand) <= avail {
			tail = cand
		} else {
			break
		}
	}
	if runewidth.StringWidth(tail) > avail {
		rs := []rune(tail)
		for len(rs) > 1 && runewidth.StringWidth(string(rs)) > avail {
			rs = rs[1:]
		}
		return head + string(rs)
	}
	return head + tail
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
