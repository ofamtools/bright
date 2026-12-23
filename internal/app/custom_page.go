package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

type customPageLine struct {
	text  string
	fg    vt.Color
	bg    vt.Color
	attrs vt.Attr
	rule  bool
}

func (a *App) customPagesList() []domain.Record {
	if a.store == nil {
		return nil
	}
	recs, err := a.store.List(context.Background(), domain.Query{Kind: "page", Limit: 500})
	if err != nil {
		return nil
	}
	showArchived := a.settingBool("ui.show_archived", false)
	out := make([]domain.Record, 0, len(recs))
	for _, r := range recs {
		if !showArchived && r.BoolProp("archived") {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := out[i].BoolProp("pinned"), out[j].BoolProp("pinned")
		if pi != pj {
			return pi
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func (a *App) activeCustomPage() (domain.Record, bool) {
	if a.store == nil || a.ui.customPageID == "" {
		return domain.Record{}, false
	}
	rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: a.ui.customPageID})
	if err != nil {
		return domain.Record{}, false
	}
	return rec, true
}

func (a *App) openCustomPage(pageIDStr string) {
	if a.store == nil || strings.TrimSpace(pageIDStr) == "" {
		a.openCustomPagesPicker()
		return
	}
	rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: pageIDStr})
	if err != nil {
		a.setStatus("Custom page not found: "+pageIDStr, true)
		return
	}
	if rec.BoolProp("unread") {
		_, _ = a.store.SetProperty(context.Background(), rec.Ref(), "unread", false)
	}
	if a.ui.page != pageCustom || a.ui.customPageID != rec.ID {
		a.pushNavHistory()
	}
	a.ui.page = pageCustom
	a.ui.customPageID = rec.ID
	a.ui.customPageScroll = 0
	a.setStatus("Custom Page · "+rec.Title()+" (j/k scroll · e edit · g v switch · ctrl+o back)", false)
}

func (a *App) openCustomPagesPicker() {
	pages := a.customPagesList()
	items := make([]pickerItem, 0, len(pages)+1)
	for _, p := range pages {
		badge := cmp.Or(p.StringProp("pageKind"), "markdown")
		if p.BoolProp("pinned") {
			badge = "📌 " + badge
		} else if p.BoolProp("unread") {
			badge = "● " + badge
		}
		detail := strings.TrimSpace(p.StringProp("summary"))
		if detail == "" {
			if tid := p.StringProp("taskId"); tid != "" {
				detail = "◆ " + a.taskTitleByID(tid)
			} else {
				detail = p.ID
			}
		}
		items = append(items, pickerItem{
			id:     p.ID,
			label:  "▤ " + p.Title(),
			badge:  badge,
			detail: truncateTitle(detail, 48),
			color:  "violet",
		})
	}
	items = append(items, pickerItem{
		id:     "__new_page__",
		label:  "+ Create new custom page…",
		badge:  "new",
		detail: "Create a Markdown or JSON blocks page",
		color:  "emerald",
	})
	hint := "Choose a custom page (Enter open · ctrl+s/alt+n quick create)"
	if len(pages) == 0 {
		hint = "No custom pages yet · Enter to create one, or let agents publish via `bright page create`"
	}
	a.openPicker("Custom Pages (g v)", hint, items, func(it pickerItem) {
		if it.id == "__new_page__" {
			a.createForm("page")
			return
		}
		a.openCustomPage(it.id)
	})
	a.enablePickerCreate("page")
}

func (a *App) customPageRenderedLines(rec domain.Record, width int, pal render.Palette) []customPageLine {
	w := max(16, width)
	kind := strings.ToLower(strings.TrimSpace(rec.StringProp("pageKind")))
	if kind == "blocks" || (kind == "" && rec.Props["blocks"] != nil) {
		if lines := a.renderCustomPageBlocks(rec.Props["blocks"], w, pal); len(lines) > 0 {
			return lines
		}
	}
	body := rec.StringProp("body")
	if strings.TrimSpace(body) == "" {
		if summary := strings.TrimSpace(rec.StringProp("summary")); summary != "" {
			body = summary
		} else {
			return []customPageLine{{text: "(empty page — press e to edit or update via `bright page update`)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic}}
		}
	}
	return renderMarkdownLines(body, w, pal)
}

func renderMarkdownLines(md string, width int, pal render.Palette) []customPageLine {
	rawLines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var out []customPageLine
	inCode := false
	for _, raw := range rawLines {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			if inCode {
				lang := strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				lbl := "── code ──"
				if lang != "" {
					lbl = "── " + lang + " ──"
				}
				out = append(out, customPageLine{text: lbl, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			} else {
				out = append(out, customPageLine{text: "", fg: pal.Muted, bg: pal.Bg})
			}
			continue
		}
		if inCode {
			for _, wl := range wrapMultiline("  "+raw, width) {
				out = append(out, customPageLine{text: wl, fg: pal.Emerald, bg: pal.Surface})
			}
			continue
		}
		switch {
		case trim == "":
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})
		case trim == "---" || trim == "***" || trim == "___":
			out = append(out, customPageLine{rule: true, fg: pal.Border, bg: pal.Bg})
		case strings.HasPrefix(trim, "### "):
			for _, wl := range wrapMultiline(strings.TrimPrefix(trim, "### "), width) {
				out = append(out, customPageLine{text: wl, fg: pal.Cyan, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "## "):
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range wrapMultiline(strings.TrimPrefix(trim, "## "), width) {
				out = append(out, customPageLine{text: wl, fg: pal.Accent, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "# "):
			for _, wl := range wrapMultiline(strings.TrimPrefix(trim, "# "), width) {
				out = append(out, customPageLine{text: wl, fg: pal.Amber, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "> "):
			for _, wl := range wrapMultiline("│ "+strings.TrimPrefix(trim, "> "), width) {
				out = append(out, customPageLine{text: wl, fg: pal.Amber, bg: pal.Surface})
			}
		case strings.HasPrefix(trim, "- [x] ") || strings.HasPrefix(trim, "- [X] "):
			for _, wl := range wrapMultiline("  ✓ "+trim[6:], width) {
				out = append(out, customPageLine{text: wl, fg: pal.Emerald, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "- [ ] "):
			for _, wl := range wrapMultiline("  ○ "+trim[6:], width) {
				out = append(out, customPageLine{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* "):
			for _, wl := range wrapMultiline("  • "+trim[2:], width) {
				out = append(out, customPageLine{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "|") && strings.HasSuffix(trim, "|"):
			fg := pal.TextDim
			var attrs vt.Attr
			if strings.Contains(trim, "---") {
				fg = pal.Border
			}
			out = append(out, customPageLine{text: truncateTitle(trim, width), fg: fg, bg: pal.Surface, attrs: attrs})
		default:
			for _, wl := range wrapMultiline(raw, width) {
				out = append(out, customPageLine{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		}
	}
	return out
}

func (a *App) renderCustomPageBlocks(raw any, width int, pal render.Palette) []customPageLine {
	blocks := decodeBlockSlice(raw)
	if len(blocks) == 0 {
		return nil
	}
	var out []customPageLine
	for _, blk := range blocks {
		typ := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["type"])))
		switch typ {
		case "heading":
			txt := domain.FormatValue(blk["text"])
			lvl := 2
			if f, ok := blk["level"].(float64); ok && f > 0 {
				lvl = int(f)
			}
			fg := pal.Accent
			if lvl == 1 {
				fg = pal.Amber
			} else if lvl >= 3 {
				fg = pal.Cyan
			}
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range wrapMultiline(txt, width) {
				out = append(out, customPageLine{text: wl, fg: fg, bg: pal.Bg, attrs: vt.AttrBold})
			}

		case "text", "markdown":
			out = append(out, renderMarkdownLines(domain.FormatValue(blk["text"]), width, pal)...)

		case "callout":
			tone := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["tone"])))
			fg := pal.Cyan
			switch tone {
			case "success", "ok", "emerald":
				fg = pal.Emerald
			case "warn", "warning", "amber":
				fg = pal.Amber
			case "danger", "error", "rose":
				fg = pal.Rose
			}
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, customPageLine{text: "▌ " + title, fg: fg, bg: pal.Surface, attrs: vt.AttrBold})
			}
			for _, wl := range wrapMultiline("▌ "+domain.FormatValue(blk["text"]), width) {
				out = append(out, customPageLine{text: wl, fg: pal.Text, bg: pal.Surface})
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "kv":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, customPageLine{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for _, it := range decodeBlockSlice(blk["items"]) {
				k := domain.FormatValue(it["key"])
				v := domain.FormatValue(it["value"])
				fg := pal.Text
				if tone := strings.TrimSpace(domain.FormatValue(it["tone"])); tone != "" {
					fg = pal.SemanticColor(tone)
				}
				line := fmt.Sprintf("  %-18s %s", truncateTitle(k, 18), v)
				for _, wl := range wrapMultiline(line, width) {
					out = append(out, customPageLine{text: wl, fg: fg, bg: pal.Bg})
				}
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "checklist":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, customPageLine{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for _, it := range decodeBlockSlice(blk["items"]) {
				done := formFieldBool(it["done"])
				lbl := cmp.Or(domain.FormatValue(it["label"]), domain.FormatValue(it["text"]))
				glyph := "○ "
				fg := pal.Text
				if done {
					glyph = "✓ "
					fg = pal.Emerald
				}
				for _, wl := range wrapMultiline("  "+glyph+lbl, width) {
					out = append(out, customPageLine{text: wl, fg: fg, bg: pal.Bg})
				}
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "table":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, customPageLine{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			cols := extractStringSlice(blk["columns"])
			var rows [][]string
			if rawRows, ok := blk["rows"].([]any); ok {
				for _, rr := range rawRows {
					rows = append(rows, extractStringSlice(rr))
				}
			}
			colCount := len(cols)
			for _, rr := range rows {
				if len(rr) > colCount {
					colCount = len(rr)
				}
			}
			if colCount > 0 {
				colW := max(8, (width-2)/colCount)
				fmtRow := func(cells []string) string {
					var b strings.Builder
					b.WriteString(" ")
					for i := 0; i < colCount; i++ {
						cell := ""
						if i < len(cells) {
							cell = cells[i]
						}
						cell = truncateTitle(cell, max(4, colW-2))
						fmt.Fprintf(&b, "%-*s", colW, cell)
					}
					return strings.TrimRight(b.String(), " ")
				}
				if len(cols) > 0 {
					out = append(out, customPageLine{text: fmtRow(cols), fg: pal.Amber, bg: pal.Surface, attrs: vt.AttrBold})
					out = append(out, customPageLine{rule: true, fg: pal.Border, bg: pal.Bg})
				}
				for _, rr := range rows {
					out = append(out, customPageLine{text: fmtRow(rr), fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "code":
			title := strings.TrimSpace(domain.FormatValue(blk["title"]))
			lang := strings.TrimSpace(domain.FormatValue(blk["lang"]))
			hdr := "── code ──"
			if title != "" {
				hdr = "── " + title + " ──"
			} else if lang != "" {
				hdr = "── " + lang + " ──"
			}
			out = append(out, customPageLine{text: hdr, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			code := strings.ReplaceAll(domain.FormatValue(blk["code"]), "\r\n", "\n")
			for _, cl := range strings.Split(code, "\n") {
				for _, wl := range wrapMultiline("  "+cl, width) {
					out = append(out, customPageLine{text: wl, fg: pal.Emerald, bg: pal.Surface})
				}
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "records":
			// Live store query block: renders live records directly from SQLite!
			rKind := strings.TrimSpace(domain.FormatValue(blk["kind"]))
			limit := 15
			if f, ok := blk["limit"].(float64); ok && f > 0 {
				limit = int(f)
			}
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "Live "+rKind+" records")
			out = append(out, customPageLine{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			if a.store != nil && rKind != "" {
				recs, err := a.store.List(context.Background(), domain.Query{Kind: rKind, Limit: limit})
				if err == nil && len(recs) > 0 {
					for _, r := range recs {
						st := cmp.Or(r.StringProp("status"), r.StringProp("runStatus"), r.Kind)
						line := fmt.Sprintf("  %-12s %s", truncateTitle(st, 12), r.Title())
						out = append(out, customPageLine{text: truncateTitle(line, width), fg: pal.SemanticColor(st), bg: pal.Bg})
					}
				} else {
					out = append(out, customPageLine{text: "  (no matching records)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
				}
			}
			out = append(out, customPageLine{text: "", fg: pal.Text, bg: pal.Bg})

		case "divider":
			out = append(out, customPageLine{rule: true, fg: pal.Border, bg: pal.Bg})
		}
	}
	return out
}

func decodeBlockSlice(raw any) []map[string]any {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err == nil {
			raw = parsed
		}
	}
	list, ok := raw.([]any)
	if !ok {
		if mlist, ok2 := raw.([]map[string]any); ok2 {
			return mlist
		}
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (a *App) drawCustomPage(r render.Rect, pal render.Palette) {
	a.screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	rec, ok := a.activeCustomPage()
	if !ok {
		a.screen.DrawText(r.X+2, r.Y+2, max(10, r.W-4), "No custom page selected · press g v to pick or create one.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	x := r.X + 2
	w := max(16, r.W-4)
	y := r.Y + 1

	// Header strip
	a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, ' ', pal.Text, pal.Surface, 0)
	hx := a.screen.DrawBadge(x, r.Y, r.X+r.W-2, "▤ PAGE", pal.Bg, pal.Accent, true) + 1
	kind := cmp.Or(rec.StringProp("pageKind"), "markdown")
	hx = a.screen.DrawBadge(hx, r.Y, r.X+r.W-2, kind, pal.Bg, pal.Cyan, false) + 1
	if rec.BoolProp("pinned") {
		hx = a.screen.DrawBadge(hx, r.Y, r.X+r.W-2, "📌 PINNED", pal.Bg, pal.Amber, true) + 1
	}
	a.screen.DrawTruncated(hx, r.Y, max(8, r.X+r.W-hx-2), rec.Title(), pal.Text, pal.Surface, vt.AttrBold)

	metaParts := []string{rec.ID}
	if tid := rec.StringProp("taskId"); tid != "" {
		metaParts = append(metaParts, "◆ "+a.taskTitleByID(tid))
	}
	if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" {
		metaParts = append(metaParts, sum)
	}
	a.screen.DrawTruncated(x, r.Y+1, w, strings.Join(metaParts, " · "), pal.Muted, pal.Surface, 0)

	bodyY := r.Y + 3
	footerY := r.Y + r.H - 1
	viewH := max(1, footerY-bodyY)

	lines := a.customPageRenderedLines(rec, w, pal)
	maxScroll := max(0, len(lines)-viewH)
	if a.ui.customPageScroll > maxScroll {
		a.ui.customPageScroll = maxScroll
	}
	if a.ui.customPageScroll < 0 {
		a.ui.customPageScroll = 0
	}

	rendered := 0
	for i := 0; i < viewH; i++ {
		idx := a.ui.customPageScroll + i
		if idx >= len(lines) {
			break
		}
		rendered++
		ln := lines[idx]
		ry := bodyY + i
		if ln.rule {
			a.screen.DrawHLine(x, ry, w, ln.fg, ln.bg)
			continue
		}
		if ln.bg != pal.Bg {
			a.screen.FillRect(render.Rect{X: x, Y: ry, W: w, H: 1}, ' ', ln.fg, ln.bg, 0)
		}
		a.screen.DrawTruncated(x, ry, w, ln.text, ln.fg, ln.bg, ln.attrs)
	}
	a.drawScrollBadge(r.X+r.W-2, r.Y, a.ui.customPageScroll, rendered, len(lines), pal, pal.Surface)

	// Footer strip
	a.screen.FillRect(render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	a.screen.DrawTruncated(x, footerY, w, "j/k/ctrl+u/d scroll · gg/G top/bottom · e edit · g r relate · g v pages · ctrl+o back", pal.Muted, pal.Surface, 0)
	_ = y
}
