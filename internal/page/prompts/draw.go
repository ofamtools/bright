package prompts

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

const (
	rowsTop         = 4 // header + subtitle/breadcrumbs + rule + spacer
	previewMinWidth = 84
)

func fits(w, h int) bool { return w >= 28 && h >= 10 }

func listVisibleLines(h int) int { return max(1, h-rowsTop-1) }

func layoutSplit(r render.Rect) (left, right render.Rect, hasPreview bool) {
	if r.W < previewMinWidth {
		return r, render.Rect{}, false
	}
	leftW := max(34, min(56, (r.W*44)/100))
	left = render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}
	right = render.Rect{X: r.X + leftW + 1, Y: r.Y, W: r.W - leftW - 1, H: r.H}
	return left, right, true
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		return
	}
	nested := p.nestedEnabled(s)
	rows := p.rows(s)

	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	// Line 1: Title + breadcrumbs + optional search badge
	tx := c.Screen.DrawText(padX, y, contentW, "Saved Prompts", pal.Text, pal.Bg, vt.AttrBold) + 2
	if !nested {
		tx = c.Screen.DrawBadge(tx, y, padX+contentW, "FLAT MODE", pal.Bg, pal.Muted, false) + 1
	} else {
		maxX := padX + contentW
		for ci, seg := range p.breadcrumbs() {
			if tx >= maxX {
				break
			}
			if ci > 0 {
				tx = c.Screen.DrawTruncated(tx, y, max(0, maxX-tx), " › ", pal.Cyan, pal.Bg, vt.AttrBold)
			}
			startX := tx
			tx = c.Screen.DrawTruncated(tx, y, max(0, maxX-tx), seg, pal.Cyan, pal.Bg, vt.AttrBold)
			if tx > startX {
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: startX, Y: y, W: tx - startX, H: 1},
					Scope: "page", Kind: "crumb", ID: seg, Index: ci,
				})
			}
		}
		tx++
	}
	if filter := strings.TrimSpace(p.search.Text()); filter != "" && tx < padX+contentW-8 {
		c.Screen.DrawBadge(tx+1, y, padX+contentW, fmt.Sprintf("FILTER: %s", filter), pal.Bg, pal.Amber, true)
	}
	y++

	// Line 2: Key hint subtitle
	hint := "l/space/enter drill · h/bksp back · enter open · n/a new · e edit · r run · / filter"
	if !nested {
		hint = "enter open · n/a new · e edit · r run · * star · / filter (ui.prompts_page=false)"
	}
	c.Screen.DrawTruncated(padX, y, contentW, hint, pal.Muted, pal.Bg, 0)
	y++
	c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)

	bodyRect := render.Rect{X: r.X, Y: r.Y + rowsTop, W: r.W, H: max(1, r.H-rowsTop-1)}
	left, right, hasPreview := layoutSplit(bodyRect)

	c.Screen.AddHit(render.HitZone{Rect: left, Scope: "page", Kind: "region", ID: "list"})
	if hasPreview {
		c.Screen.AddHit(render.HitZone{Rect: right, Scope: "page", Kind: "region", ID: "preview"})
	}

	p.drawList(c, s, left, rows, r.Y+1)
	if hasPreview {
		c.Screen.DrawVLine(left.X+left.W, bodyRect.Y, bodyRect.H, pal.Border, pal.Bg)
		p.drawPreview(c, s, right, rows)
	}
}

func (p *Page) drawList(c page.Canvas, s page.Snapshot, area render.Rect, rows []navRow, badgeY int) {
	pal := c.Palette
	padX := area.X + 3
	contentW := max(10, area.W-5)
	y := area.Y
	bottom := area.Y + area.H

	if len(rows) == 0 {
		msg := "No saved prompts match. Press n to create one."
		if strings.TrimSpace(p.search.Text()) != "" {
			msg = "No matching folders or prompts. Press esc to clear filter."
		}
		c.Screen.DrawTruncated(padX, y+1, contentW, msg, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	view := p.cursor
	if p.lastH == 0 {
		view.SettleHeights(len(rows), area.H, func(row int, first bool) int {
			return rowHeight(rows, row, first)
		})
	}
	cur := view.At(len(rows))
	start := view.Top()
	lastSection := ""
	rendered := 0

	for i := start; i < len(rows); i++ {
		row := rows[i]
		if i > start && y+rowHeight(rows, i, false) > bottom {
			break
		}
		if y >= bottom {
			break
		}
		rendered++

		if row.section != "" && row.section != lastSection {
			if lastSection != "" || i > start {
				y++
			}
			c.Screen.DrawTruncated(padX, y, contentW, row.section, pal.Muted, pal.Bg, vt.AttrBold)
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
				Scope: "page", Kind: "section", ID: row.section, Index: i,
			})
			y++
			lastSection = row.section
		}
		if y >= bottom {
			break
		}

		sel := c.Live && i == cur
		bg := pal.Bg
		if sel {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		starred := row.kind == rowPrompt && s.Starred(row.rec)
		gx := c.Screen.DrawStarGutter(padX, y, starred, bg, pal)

		switch row.kind {
		case rowBack:
			c.Screen.DrawTruncated(gx, y, contentW-(gx-padX), row.label, pal.Cyan, bg, vt.AttrBold)
			if labelEnd := gx + len([]rune(row.label)) + 2; labelEnd < padX+contentW-4 {
				c.Screen.DrawTruncated(labelEnd, y, padX+contentW-labelEnd, row.detail, pal.Muted, bg, 0)
			}
		case rowFolder:
			c.Screen.DrawText(gx, y, 2, row.icon, pal.SemanticColor(row.color), bg, vt.AttrBold)
			labelW := max(10, min(24, contentW/2))
			c.Screen.DrawTruncated(gx+2, y, labelW, row.label, pal.Text, bg, vt.AttrBold)
			colX := gx + 2 + labelW + 1
			if row.badge != "" && colX < padX+contentW-2 {
				colX = c.Screen.DrawText(colX, y, padX+contentW-colX, "["+row.badge+"]", pal.SemanticColor(row.color), bg, 0) + 1
			}
			if colX < padX+contentW-4 {
				c.Screen.DrawTruncated(colX, y, padX+contentW-colX, "› "+row.detail, pal.TextDim, bg, 0)
			}
		case rowPrompt:
			c.Screen.DrawText(gx, y, 2, row.icon, pal.SemanticColor(row.color), bg, vt.AttrBold)
			titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
			rowEnd := page.DrawRightDots(c.Screen, gx+14, padX+contentW, y, row.rec, bg, pal, s)
			titleW := max(10, min(26, (rowEnd-(gx+2))*55/100))
			c.Screen.DrawTruncated(gx+2, y, min(titleW, max(4, rowEnd-(gx+2))), row.label, titleFG, bg, titleAttr)
			colX := gx + 2 + titleW + 1
			if colX < rowEnd-2 && row.detail != "" {
				c.Screen.DrawTruncated(colX, y, rowEnd-colX, row.detail, pal.TextDim, bg, 0)
			}
		}
		if row.kind == rowPrompt {
			c.Screen.MarkRecord(row.rec, render.Rect{X: padX, Y: y, W: contentW, H: 1})
		}
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
			Scope: "page", Kind: "row", ID: row.label, Index: i,
		})
		y++
	}
	c.Screen.DrawScrollBadge(padX+contentW, badgeY, start, rendered, len(rows), pal, pal.Bg)
}

func (p *Page) drawPreview(c page.Canvas, s page.Snapshot, area render.Rect, rows []navRow) {
	pal := c.Palette
	if area.W < 20 || area.H < 4 {
		return
	}
	padX := area.X + 2
	contentW := max(12, area.W-4)
	y := area.Y
	bottom := area.Y + area.H

	if len(rows) == 0 {
		c.Screen.DrawTruncated(padX, y, contentW, "No prompt selected", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	cur := rows[p.cursor.At(len(rows))]
	switch cur.kind {
	case rowPrompt:
		p.drawPromptPreview(c, s, padX, y, contentW, bottom, cur.rec)
	case rowFolder:
		p.drawFolderPreview(c, s, padX, y, contentW, bottom, cur)
	case rowBack:
		c.Screen.DrawTruncated(padX, y, contentW, cur.label, pal.Cyan, pal.Bg, vt.AttrBold)
		y += 2
		c.Screen.DrawTruncated(padX, y, contentW, cur.detail, pal.TextDim, pal.Bg, 0)
		y += 2
		c.Screen.DrawTruncated(padX, y, contentW, "Path: "+strings.Join(p.breadcrumbs(), " › "), pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawPromptPreview(c page.Canvas, s page.Snapshot, padX, y, contentW, bottom int, rec domain.Record) {
	pal := c.Palette
	projByID, _ := projectIndex(s)

	// Title + star
	starred := s.Starred(rec)
	titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
	tx := padX
	if starred {
		tx = c.Screen.DrawText(tx, y, 2, render.StarGlyph+" ", pal.Amber, pal.Bg, vt.AttrBold)
	}
	c.Screen.DrawTruncated(tx, y, max(8, padX+contentW-tx), rec.Title(), titleFG, pal.Bg, titleAttr)
	y++
	if y >= bottom {
		return
	}

	// ID line
	c.Screen.DrawTruncated(padX, y, contentW, rec.Ref().String(), pal.Muted, pal.Bg, 0)
	y++
	if y >= bottom {
		return
	}

	// Metadata badges (category, scopeKind, targetKind, project, model)
	bx := padX
	maxX := padX + contentW
	cat := promptCategory(rec)
	catCol := pal.Violet
	if isSummarizePrompt(rec) {
		catCol = pal.Cyan
	} else if cat == "review" {
		catCol = pal.Amber
	}
	bx = c.Screen.DrawBadge(bx, y, maxX, strings.ToUpper(cat), pal.Bg, catCol, true) + 1
	if sk := promptScopeKind(rec); sk != "" && bx < maxX-6 {
		bx = c.Screen.DrawBadge(bx, y, maxX, "scope:"+sk, pal.Bg, pal.Blue, false) + 1
	}
	if tk := promptTargetKind(rec); tk != "" && bx < maxX-6 {
		bx = c.Screen.DrawBadge(bx, y, maxX, "kind:"+tk, pal.Bg, pal.Amber, false) + 1
	}
	if m := promptModel(rec); m != "" && bx < maxX-6 {
		bx = c.Screen.DrawBadge(bx, y, maxX, "model:"+m, pal.Bg, pal.Emerald, false) + 1
	}
	y++
	if y >= bottom {
		return
	}

	// Project & tags metadata line
	var metaParts []string
	if projLabel := resolveProjectLabel(rec, projByID, s); projLabel != "" {
		metaParts = append(metaParts, "Project: "+projLabel)
	}
	if model := promptModel(rec); model != "" {
		metaParts = append(metaParts, "Model: "+model)
	}
	if tags := rec.Tags(); len(tags) > 0 {
		var tagStrs []string
		for _, tg := range tags {
			tagStrs = append(tagStrs, "#"+tg)
		}
		metaParts = append(metaParts, strings.Join(tagStrs, " "))
	}
	if len(metaParts) > 0 {
		c.Screen.DrawTruncated(padX, y, contentW, strings.Join(metaParts, " · "), pal.TextDim, pal.Bg, 0)
		y++
		if y >= bottom {
			return
		}
	}
	if n := page.DrawDetailDots(c.Screen, padX, y, contentW, rec, pal.Bg, pal, s); n > 0 {
		y += n
		if y >= bottom {
			return
		}
	}

	c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
	y++
	if y >= bottom {
		return
	}

	// Body heading + scroll indicator
	body := promptBody(rec)
	pills := refpill.For(s)
	lines := view.Rich(s, pills, body, max(12, contentW))
	scroll := min(p.previewScroll, max(0, len(lines)-1))
	heading := "PROMPT TEMPLATE"
	if scroll > 0 {
		heading = fmt.Sprintf("PROMPT TEMPLATE (line %d/%d · J/K scroll)", scroll+1, len(lines))
	}
	c.Screen.DrawTruncated(padX, y, contentW, heading, pal.Muted, pal.Bg, vt.AttrBold)
	y++
	if y >= bottom {
		return
	}

	footerReserve := 2
	bodyBottom := max(y, bottom-footerReserve)
	if len(lines) == 0 {
		c.Screen.DrawTruncated(padX, y, contentW, "(empty prompt body — press e to edit)", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		for i := scroll; i < len(lines) && y < bodyBottom; i++ {
			lines[i].Draw(c.Screen, padX, y, contentW, pills, refpill.Look{FG: pal.Text, BG: pal.Bg}, pal)
			y++
		}
	}

	// Footer actions hint
	if bottom-1 >= y {
		c.Screen.DrawTruncated(padX, bottom-1, contentW, "enter open · e edit · r run · * star · J/K scroll", pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawFolderPreview(c page.Canvas, s page.Snapshot, padX, y, contentW, bottom int, folder navRow) {
	pal := c.Palette
	c.Screen.DrawText(padX, y, 2, folder.icon, pal.SemanticColor(folder.color), pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(padX+2, y, max(8, contentW-2), folder.label, pal.Text, pal.Bg, vt.AttrBold)
	y++
	if y >= bottom {
		return
	}
	c.Screen.DrawTruncated(padX, y, contentW, folder.detail, pal.TextDim, pal.Bg, 0)
	y++
	if y >= bottom {
		return
	}
	c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
	y++
	if y >= bottom {
		return
	}

	// Peek inside target folder (skipping its leading ← Back row)
	childRows := buildRows(s, folder.target.level, folder.target.key, folder.label, lookup{}, true)
	var previewRows []navRow
	for _, cr := range childRows {
		if cr.kind != rowBack {
			previewRows = append(previewRows, cr)
		}
	}

	c.Screen.DrawTruncated(padX, y, contentW, fmt.Sprintf("CONTENTS (%d)", len(previewRows)), pal.Muted, pal.Bg, vt.AttrBold)
	y++
	if y >= bottom {
		return
	}

	bodyBottom := max(y, bottom-2)
	if len(previewRows) == 0 {
		c.Screen.DrawTruncated(padX, y, contentW, "Empty folder · press enter to open or n to create a prompt here", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		for _, cr := range previewRows {
			if y >= bodyBottom {
				break
			}
			c.Screen.DrawText(padX, y, 2, cmp.Or(cr.icon, "·"), pal.SemanticColor(cr.color), pal.Bg, vt.AttrBold)
			suffix := ""
			if cr.badge != "" {
				suffix = " [" + cr.badge + "]"
			}
			c.Screen.DrawTruncated(padX+2, y, max(8, contentW-2), cr.label+suffix, pal.Text, pal.Bg, 0)
			y++
		}
	}

	if bottom-1 >= y {
		c.Screen.DrawTruncated(padX, bottom-1, contentW, "l / space / enter drill in · n new prompt here", pal.Muted, pal.Bg, 0)
	}
}
