package questions

import (
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/view"
	"bright/internal/vt"
)

func visualLinesEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_visual_lines", true)
}

const (
	groupsTop  = 5 // lines above the first group
	groupLines = 2
	sheetTop   = 4 // lines above the first card
)

// split divides the area into the groups on the left and the sheet. It is false when the
// area is too small to draw.
func split(area render.Rect) (side, sheet render.Rect, ok bool) {
	w := max(24, min(36, area.W*30/100))
	side = render.Rect{X: area.X, Y: area.Y, W: w, H: area.H}
	sheet = render.Rect{X: area.X + w, Y: area.Y, W: area.W - w, H: area.H}
	return side, sheet, area.W >= 30 && area.H >= 10
}

// sheetLines is the space for cards in the sheet.
func sheetLines(sheet render.Rect) int { return max(4, sheet.H-sheetTop-2) }

func groupRowHeight(groups []group, row int, first, splitSections bool) int {
	if !splitSections {
		return groupLines
	}
	if first {
		return groupLines + 1 // section heading + group row
	}
	if row > 0 && groups[row].kind != groups[row-1].kind {
		return groupLines + 2 // blank spacer + section heading + group row
	}
	return groupLines
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.lastW, p.lastH = in.W, in.H
	side, sheet, ok := split(render.Rect{W: in.W, H: in.H})
	if !ok {
		return
	}
	p.editor.SetWrapWidth(max(cardInnerW(sheet.W-4)-2, 10))
	p.editor.SetWrapMode(textedit.WrapInput)
	p.editor.SetVisualLines(visualLinesEnabled(s))
	splitSections := s.Flag("ui.questions_split_sections", true)
	groups := groupQuestions(p.filter, s)
	avail := max(groupLines, side.H-groupsTop-1)
	p.groups.SettleHeights(len(groups), avail, func(row int, first bool) int {
		return groupRowHeight(groups, row, first, splitSections)
	})
	if grp, ok := p.active(groups); ok {
		p.items.SettleHeights(len(grp.questions)+1, sheetLines(sheet), func(row int, _ bool) int {
			return p.cardHeight(grp, row, sheet.W-4) + 1
		})
		p.settleScroll(grp, sheet)
	}
}

// cardHeight is the height of one sheet row in a sheet of width w.
func (p *Page) cardHeight(grp group, row, w int) int {
	if row == len(grp.questions) {
		return 3 // submit row
	}
	return p.measureCard(grp.from, row+1, grp.questions[row], cardInnerW(w))
}

// cardInnerW is the text width of a card of width w.
func cardInnerW(w int) int { return max(w-4, 16) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	side, sheet, ok := split(c.Area)
	if !ok {
		return
	}
	p.editor.SetVisualLines(visualLinesEnabled(s))
	splitSections := s.Flag("ui.questions_split_sections", true)
	groups := groupQuestions(p.filter, s)
	p.drawGroups(c, side, groups, splitSections)
	p.drawSheet(c, sheet, groups, s)
}

func kindBadgeColor(kind string, openCount int, pal render.Palette) vt.Color {
	if kind == KindMyQuestion {
		return pal.Cyan
	}
	if kind == KindOffScreen {
		return pal.Muted
	}
	if openCount > 0 {
		return pal.Amber
	}
	return pal.Emerald
}

func emptyText(filter string) string {
	if filter == filterOffScreen {
		return "Nothing was read off a screen."
	}
	return "No " + filter + " questions."
}

func sectionCounts(groups []group, kind string) (items, open int) {
	for _, g := range groups {
		if g.kind != kind {
			continue
		}
		items += len(g.questions)
		open += g.openCount
	}
	return items, open
}

func drawSectionHeader(c page.Canvas, x, y, w int, kind string, items, open int) {
	pal := c.Palette
	title := SectionTitle(kind)
	var label string
	var fg vt.Color
	if kind == KindOffScreen {
		label, fg = fmt.Sprintf("▸ %s (%d)", title, items), pal.Muted
	} else if kind == KindMyQuestion {
		label = fmt.Sprintf("▸ %s (%d)", title, items)
		fg = pal.Cyan
		if items == 0 {
			fg = pal.Muted
		}
	} else {
		if open > 0 {
			label = fmt.Sprintf("▸ %s (%d open)", title, open)
			fg = pal.Amber
		} else {
			label = fmt.Sprintf("▸ %s (%d)", title, items)
			fg = pal.Muted
		}
	}
	c.Screen.DrawTruncated(x, y, w, label, fg, pal.Surface, vt.AttrBold)
}

func (p *Page) drawGroups(c page.Canvas, sideRect render.Rect, groups []group, splitSections bool) {
	pal := c.Palette
	c.Screen.FillRect(sideRect, ' ', pal.Text, pal.Surface, 0)
	c.Screen.AddHit(render.HitZone{
		Rect:  sideRect,
		Scope: "page",
		Kind:  "region",
		ID:    "groups",
	})
	c.Screen.DrawVLine(sideRect.X+sideRect.W-1, sideRect.Y, sideRect.H, pal.Border, pal.Surface)
	if p.groupsFocus {
		for ry := sideRect.Y; ry < sideRect.Y+sideRect.H; ry++ {
			c.Screen.SetCell(sideRect.X+sideRect.W-1, ry, vt.Cell{Rune: '▐', FG: pal.Focus, BG: pal.Surface, Width: 1})
		}
	}
	sx := sideRect.X + 2
	sw := sideRect.W - 3
	sy := sideRect.Y + 1
	maxY := sideRect.Y + sideRect.H - 1

	hdr := "QUESTION GROUPS"
	if p.groupsFocus {
		c.Screen.DrawBadge(sx, sy, sx+sw, hdr+" · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		c.Screen.DrawTruncated(sx, sy, sw, hdr, pal.Blue, pal.Surface, vt.AttrBold)
	}
	sy++

	// Filter pills: [open] [all] [answered]
	fx := sx
	for _, flt := range []struct{ id, label string }{
		{"open", "Open"},
		{"all", "All"},
		{"answered", "Done"},
		{filterOffScreen, "Off screen"},
	} {
		active := p.filter == flt.id
		if active {
			fx = c.Screen.DrawBadge(fx, sy, sx+sw, flt.label, pal.Bg, pal.Accent, true) + 1
		} else {
			fx = c.Screen.DrawBadge(fx, sy, sx+sw, flt.label, pal.Muted, pal.SurfaceHi, false) + 1
		}
	}
	sy++
	c.Screen.DrawTruncated(sx, sy, sw, "f filter · h/l switch pane", pal.Muted, pal.Surface, 0)
	sy += 2

	if len(groups) == 0 {
		c.Screen.DrawTruncated(sx, sy, sw, emptyText(p.filter), pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	gCur := p.groups.At(len(groups))
	start := p.groups.Top()
	rendered := 0
	forMeItems, _ := sectionCounts(groups, KindForMe)
	myItems, _ := sectionCounts(groups, KindMyQuestion)

	for i := start; i < len(groups); i++ {
		first := i == start
		rowH := groupRowHeight(groups, i, first, splitSections)
		if !first && sy+rowH > maxY {
			break
		}
		g := groups[i]
		if splitSections && (first || g.kind != groups[i-1].kind) {
			if !first {
				sy++
			}
			if sy >= sideRect.Y+sideRect.H {
				break
			}
			items, open := sectionCounts(groups, g.kind)
			drawSectionHeader(c, sx, sy, sw, g.kind, items, open)
			sy++
		}
		if sy+groupLines > sideRect.Y+sideRect.H {
			break
		}
		rendered++
		selected := i == gCur
		bg := pal.Surface
		if selected {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: sideRect.X, Y: sy, W: sideRect.W - 1, H: groupLines}, ' ', pal.Text, bg, 0)
			if p.groupsFocus {
				c.Screen.SetCell(sideRect.X, sy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				c.Screen.SetCell(sideRect.X, sy+1, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			} else {
				c.Screen.SetCell(sideRect.X, sy, vt.Cell{Rune: '▍', FG: pal.Accent, BG: bg, Width: 1})
			}
		}
		groupStarred := false
		for _, q := range g.questions {
			if q.BoolProp("starred") {
				groupStarred = true
				break
			}
		}
		if len(g.questions) > 0 {
			c.Screen.MarkRecord(g.questions[0], render.Rect{X: sideRect.X, Y: sy, W: sideRect.W - 1, H: 1})
		}
		gx := c.Screen.DrawStarGutter(sx, sy, groupStarred, bg, pal)
		c.Screen.DrawStarGutter(sx, sy+1, false, bg, pal)

		dot, dotCol := "✓", pal.Emerald
		if g.kind == KindMyQuestion {
			dot, dotCol = "◇", pal.Cyan
		} else if g.kind == KindOffScreen {
			dot, dotCol = "·", pal.Muted
		} else if g.openCount > 0 {
			dot, dotCol = "●", pal.Amber
		}
		c.Screen.DrawText(gx, sy, 2, dot, dotCol, bg, vt.AttrBold)
		titleFG, titleAttr := render.StarredText(groupStarred, pal.Text, vt.AttrBold, pal)
		c.Screen.DrawTruncated(gx+2, sy, max(sw-render.StarGutterWidth-2, 6), g.title, titleFG, bg, titleAttr)

		tagBG := kindBadgeColor(g.kind, g.openCount, pal)
		mx := c.Screen.DrawBadge(gx+2, sy+1, sx+sw, KindTag(g.kind), pal.Bg, tagBG, false) + 1
		var meta string
		if g.kind == KindMyQuestion {
			if g.openCount > 0 {
				meta = fmt.Sprintf("%d open/%d", g.openCount, len(g.questions))
			} else {
				meta = fmt.Sprintf("%d Q&A", len(g.questions))
			}
		} else if g.kind == KindOffScreen {
			meta = fmt.Sprintf("%d read", len(g.questions))
		} else if bsum := batchGroupSummary(g); bsum != "" {
			meta = fmt.Sprintf("%s · %d open", bsum, g.openCount)
		} else {
			meta = fmt.Sprintf("%d open/%d", g.openCount, len(g.questions))
		}
		if dc := p.draftCount(g); dc > 0 {
			meta += fmt.Sprintf(" · ✎%d", dc)
		}
		if remW := sx + sw - mx; remW > 0 {
			c.Screen.DrawTruncated(mx, sy+1, remW, meta, pal.Muted, bg, 0)
		}
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: sideRect.X, Y: sy, W: sideRect.W - 1, H: groupLines},
			Scope: "page",
			Kind:  "group",
			ID:    g.id,
			Index: i,
		})
		sy += groupLines
	}

	// If split sections is on and only one section has items, show the empty sibling section below when space allows.
	if splitSections && start+rendered == len(groups) && sy+3 <= maxY {
		if forMeItems > 0 && myItems == 0 {
			sy++
			drawSectionHeader(c, sx, sy, sw, KindMyQuestion, 0, 0)
			sy++
			c.Screen.DrawTruncated(sx+2, sy, max(sw-2, 6), "No logged Q&As yet", pal.Muted, pal.Surface, vt.AttrItalic)
		} else if myItems > 0 && forMeItems == 0 {
			sy++
			drawSectionHeader(c, sx, sy, sw, KindForMe, 0, 0)
			sy++
			c.Screen.DrawTruncated(sx+2, sy, max(sw-2, 6), "All caught up", pal.Muted, pal.Surface, vt.AttrItalic)
		}
	}

	c.Screen.DrawScrollBadge(sideRect.X+sideRect.W-2, sideRect.Y+1, start, rendered, len(groups), pal, pal.Surface)
}

func (p *Page) drawSheet(c page.Canvas, mainRect render.Rect, groups []group, s page.Snapshot) {
	pal := c.Palette
	c.Screen.AddHit(render.HitZone{
		Rect:  mainRect,
		Scope: "page",
		Kind:  "region",
		ID:    "sheet",
	})
	px := mainRect.X + 2
	pw := mainRect.W - 4
	py := mainRect.Y + 1
	bottomY := mainRect.Y + mainRect.H - 2

	if len(groups) == 0 {
		c.Screen.DrawText(px, py, pw, "Questions Workspace", pal.Accent, pal.Bg, vt.AttrBold)
		c.Screen.DrawText(px, py+2, pw, "No questions match the current filter. Press f to switch filter (open/all/answered), or n to record a question.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	grp, _ := p.active(groups)
	drafted := p.draftCount(grp)

	// Header row with group title + kind/task/pane badges
	hx := c.Screen.DrawTruncated(px, py, max(pw-42, 16), "? "+grp.title, pal.Accent, pal.Bg, vt.AttrBold) + 1
	if hx < px+pw-10 {
		hx = c.Screen.DrawBadge(hx, py, px+pw, KindTag(grp.kind), pal.Bg, kindBadgeColor(grp.kind, grp.openCount, pal), true) + 1
	}
	if bsum := batchGroupSummary(grp); bsum != "" && hx < px+pw-12 {
		hx = c.Screen.DrawBadge(hx, py, px+pw, "["+bsum+"]", pal.Bg, pal.Violet, true) + 1
	}
	if tl := s.TaskTitle(grp.taskID); tl != "" && hx < px+pw-12 {
		hx = c.Screen.DrawBadge(hx, py, px+pw, "◆ "+render.Truncate(tl, 20), pal.Bg, pal.Amber, true) + 1
	}
	if pl := s.PaneTitle(grp.paneID); pl != "" && hx < px+pw-10 {
		hx = c.Screen.DrawBadge(hx, py, px+pw, "▸ "+render.Truncate(pl, 16), pal.Bg, pal.Cyan, true) + 1
	}
	py++
	summaryLine := fmt.Sprintf("%d question(s) in group · %d open · %d drafted", len(grp.questions), grp.openCount, drafted)
	if grp.kind == KindMyQuestion {
		summaryLine = fmt.Sprintf("%d logged Q&A(s) · owner question log · %d drafted", len(grp.questions), drafted)
	}
	if p.editing {
		summaryLine = "INSERT · typing answer inline · Tab next question · alt+enter newline · ctrl+s submit all"
	}
	c.Screen.DrawTruncated(px, py, pw, summaryLine, pal.Muted, pal.Bg, 0)
	py++
	c.Screen.DrawHLine(px, py, pw, pal.Border, pal.Bg)
	py++

	totalItems := len(grp.questions) + 1
	cur := p.items.At(totalItems)

	rendered := 0
	for i := p.items.Top(); i < totalItems; i++ {
		h := p.cardHeight(grp, i, pw)
		full := h
		if py+3 > bottomY {
			break
		}
		if py+h > bottomY {
			if i == cur {
				h = bottomY - py
			} else {
				break
			}
		}
		rendered++
		focused := !p.groupsFocus && c.Live && i == cur
		cardRect := render.Rect{X: px, Y: py, W: pw, H: h}
		itemID := "submit"
		if i < len(grp.questions) {
			itemID = grp.questions[i].ID
		}
		c.Screen.AddHit(render.HitZone{
			Rect:  cardRect,
			Scope: "page",
			Kind:  "item",
			ID:    itemID,
			Index: i,
		})
		if i == len(grp.questions) {
			drawSubmitCard(c, cardRect, drafted, len(grp.questions), focused)
		} else if h < full {
			p.drawCutCard(c, s, cardRect, full, p.offset(grp, i), i+1, grp.questions[i], focused)
		} else {
			p.drawCard(c, s, cardRect, i+1, grp.questions[i], focused)
		}
		py += h + 1
	}
	c.Screen.DrawScrollBadge(px+pw, mainRect.Y+1, p.items.Top(), rendered, totalItems, pal, pal.Bg)

	// Sticky footer bar
	foot := "j/k move · i/enter answer inline · 1-9/h/l pick choice · tab next Q · S / ctrl+s submit all · c clear draft · x dismiss · f filter"
	if grp.batchID != "" {
		foot = "j/k move · i/enter answer · 1-9 pick · B batch form · S / ctrl+s submit batch · c clear · f filter"
	}
	if p.editing {
		foot = "INSERT · tab next Q · shift+tab prev Q · alt+enter newline · enter/esc save draft · ctrl+s submit all"
	}
	c.Screen.DrawTruncated(px, bottomY, pw, foot, pal.Muted, pal.Bg, 0)
}

// detailsOf lays out the explanation of a question.
func detailsOf(s page.Snapshot, pills refpill.Set, q domain.Record, w int) []view.RichLine {
	details := q.StringProp("details")
	if strings.TrimSpace(details) == "" {
		return nil
	}
	return view.Rich(s, pills, details, w)
}

func (p *Page) measureCard(s page.Snapshot, num int, q domain.Record, innerW int) int {
	titleLines := render.Wrap(FullText(q), p.titleWidth(num, q, innerW))
	detailLines := detailsOf(s, refpill.For(s), q, innerW)
	opts := choices(q)

	h := 2 // top+bottom border
	h += max(1, len(titleLines))
	h += len(detailLines)
	if len(opts) > 0 {
		h += len(opts)
	}
	h += 1 + p.answerHeight(q, innerW) // answer label/box
	return max(5, h)
}

// answerHeight is the lines of a card's answer, without its label.
func (p *Page) answerHeight(q domain.Record, innerW int) int {
	editing := p.editing && p.editID == q.ID
	ansText := p.drafts[q.ID]
	if editing {
		ansText = p.editor.String()
	} else if ansText == "" {
		ansText = q.StringProp("answer")
	}
	ansLines := render.Wrap(ansText, max(innerW-4, 10))
	if editing {
		wrapped, _, _ := render.WrapInput(ansText, p.editor.Cursor(), max(innerW-4, 10))
		ansLines = wrapped
	}
	if editing {
		return max(2, min(len(ansLines), 6))
	}
	return max(1, min(len(ansLines), 6))
}

func (p *Page) drawCard(c page.Canvas, s page.Snapshot, box render.Rect, num int, q domain.Record, focused bool) {
	pal := c.Palette
	editing := p.editing && p.editID == q.ID
	draft := p.drafts[q.ID]
	saved := q.StringProp("answer")
	st := q.StringProp("status")

	bg := pal.Surface
	border := pal.Border
	if st == "open" && draft == "" && IsForMe(q) {
		border = pal.Amber
	}
	if draft != "" {
		border = pal.Cyan
	}
	if focused {
		bg = pal.FocusBg
		border = pal.Focus
	}
	if editing {
		border = pal.Emerald
	}
	c.Screen.DrawBox(box, border, bg, true)
	if focused {
		for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
			c.Screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: border, BG: bg, Width: 1})
		}
	}

	x := box.X + 2
	iw := max(box.W-4, 10)
	y := box.Y + 1
	maxY := box.Y + box.H - 1

	// Question number + status badge + wrapped question title
	badgeTxt, badgeBG := p.badgeLabel(q), pal.SemanticColor(st)
	if editing {
		badgeBG = pal.Emerald
	} else if strings.TrimSpace(draft) != "" {
		badgeBG = pal.Cyan
	}
	qPrefix := fmt.Sprintf("Q%d", num)
	bx := c.Screen.DrawBadge(x, y, x+iw, qPrefix, pal.Bg, pal.Accent, true) + 1
	bx = c.Screen.DrawBadge(bx, y, x+iw, badgeTxt, pal.Bg, badgeBG, true) + 1
	if bb := domain.BatchBadge(q); bb != "" {
		bx = c.Screen.DrawBadge(bx, y, x+iw, bb, pal.Bg, pal.Violet, true) + 1
	}

	firstW := max(x+iw-bx, 10)
	titleLines := render.Wrap(FullText(q), firstW)
	if len(titleLines) > 0 && y < maxY {
		c.Screen.DrawText(bx, y, firstW, titleLines[0], pal.Text, bg, vt.AttrBold)
		y++
		for _, tl := range titleLines[1:] {
			if y >= maxY {
				break
			}
			c.Screen.DrawText(x, y, iw, tl, pal.Text, bg, vt.AttrBold)
			y++
		}
	}

	// Wrapped details / context
	pills := refpill.For(s)
	for _, line := range detailsOf(s, pills, q, iw) {
		if y >= maxY {
			break
		}
		line.Draw(c.Screen, x, y, iw, pills, refpill.Look{FG: pal.TextDim, BG: bg}, pal)
		y++
	}

	// Inline numbered choices (1..9 quick pick!)
	opts := choices(q)
	recChoice := q.StringProp("recommended")
	activeAns := draft
	if activeAns == "" {
		activeAns = saved
	}
	for ci, ch := range opts {
		if y >= maxY-1 {
			break
		}
		isSel := ch == activeAns
		marker := "○"
		fg := pal.TextDim
		var attrs vt.Attr
		if isSel {
			marker = "●"
			fg = pal.Emerald
			attrs = vt.AttrBold
		}
		line := fmt.Sprintf(" %s %d. %s", marker, ci+1, ch)
		if recChoice != "" && ch == recChoice {
			line += "  ★ recommended"
		}
		c.Screen.DrawTruncated(x, y, iw, line, fg, bg, attrs)
		y++
	}

	// Inline answer box (live wrapped multi-line editor when editing, else wrapped draft/answer)
	if y >= maxY {
		return
	}
	ansLabel := "Answer:"
	if editing {
		ansLabel = "Answer (INSERT · Tab next · ctrl+s submit):"
	} else if draft != "" {
		ansLabel = "Drafted answer (pending ctrl+s submit):"
	} else if saved != "" {
		if IsMyQuestion(q) {
			ansLabel = "Logged answer (i/enter to revise):"
		} else {
			ansLabel = "Submitted answer (i/enter to revise):"
		}
	}
	c.Screen.DrawTruncated(x, y, iw, ansLabel, pal.Blue, bg, vt.AttrBold)
	y++

	remH := maxY - y
	if remH <= 0 {
		return
	}
	edW := max(iw-2, 10)
	if editing {
		p.editor.SetWrapWidth(edW)
		p.editor.SetWrapMode(textedit.WrapInput)
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: remH}, ' ', pal.Text, pal.Bg, 0)
		wrapped, curRow, curCol := render.WrapInput(p.editor.String(), p.editor.Cursor(), edW)
		scrollRow := 0
		if curRow >= remH {
			scrollRow = curRow - remH + 1
		}
		for row := 0; row < remH; row++ {
			idx := scrollRow + row
			if idx >= len(wrapped) {
				break
			}
			c.Screen.DrawText(x+1, y+row, edW, wrapped[idx], pal.Amber, pal.Bg, vt.AttrBold)
		}
		c.Screen.SetCursor(x+1+min(curCol, edW-1), y+(curRow-scrollRow), true)
		return
	}

	displayText := draft
	displayFG := pal.Cyan
	if displayText == "" {
		displayText = saved
		displayFG = pal.Emerald
	}
	if strings.TrimSpace(displayText) == "" {
		hint := "press i / enter to type answer inline"
		if len(opts) > 0 {
			hint = "press 1-" + strconv.Itoa(len(opts)) + " or h/l to pick choice, or i/enter for custom answer"
		}
		c.Screen.DrawTruncated(x+1, y, edW, hint, pal.Muted, bg, vt.AttrItalic)
		return
	}
	lines := render.Wrap(displayText, edW)
	for row := 0; row < remH && row < len(lines); row++ {
		line := lines[row]
		if row == remH-1 && len(lines) > remH {
			more := fmt.Sprintf(" (+%d more)", len(lines)-remH)
			line = render.Truncate(line, max(edW-len(more), 4)) + more
		}
		c.Screen.DrawText(x+1, y+row, edW, line, displayFG, bg, 0)
	}
}

func drawSubmitCard(c page.Canvas, box render.Rect, drafted, total int, focused bool) {
	pal := c.Palette
	bg := pal.Surface
	border := pal.Border
	fg := pal.Muted
	if drafted > 0 {
		border = pal.Emerald
		fg = pal.Emerald
	}
	if focused {
		bg = pal.FocusBg
		border = pal.Focus
		fg = pal.Text
	}
	c.Screen.DrawBox(box, border, bg, true)
	label := fmt.Sprintf("✓ Submit All Drafted Answers (%d / %d)  ·  Enter / S / ctrl+s", drafted, total)
	if drafted == 0 {
		label = fmt.Sprintf("○ No drafted answers yet (0 / %d) — answer questions above then press S / ctrl+s", total)
	}
	c.Screen.DrawTruncated(box.X+2, box.Y+1, max(box.W-4, 10), label, fg, bg, vt.AttrBold)
}
