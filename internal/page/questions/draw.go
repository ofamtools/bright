package questions

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

const (
	groupsTop  = 5 // lines above the first group
	groupLines = 2
	sheetTop   = 4 // lines above the first card
)

func visualLinesEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag("ui.readline_visual_lines", true)
}

// split divides the area into the groups on the left and the sheet.
func split(area render.Rect) (side, sheet render.Rect, ok bool) {
	w := max(24, min(36, area.W*30/100))
	return render.Rect{X: area.X, Y: area.Y, W: w, H: area.H}, render.Rect{X: area.X + w, Y: area.Y, W: area.W - w, H: area.H}, area.W >= 30 && area.H >= 10
}

func sheetLines(sheet render.Rect) int { return max(4, sheet.H-sheetTop-2) }
func cardInnerW(w int) int             { return max(w-4, 16) }

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.lastW, p.lastH = in.W, in.H
	_, sheet, ok := split(render.Rect{W: in.W, H: in.H})
	if !ok {
		return
	}
	p.editor.SetWrapWidth(max(cardInnerW(sheet.W-4)-2, 10))
	p.editor.SetWrapMode(textedit.WrapInput)
	p.editor.SetVisualLines(visualLinesEnabled(s))
	if grp, ok := p.active(p.groupsData); ok {
		p.items.SettleHeights(len(grp.questions)+1, sheetLines(sheet), func(row int, _ bool) int {
			return p.cardHeight(grp, row, sheet.W-4) + 1
		})
		p.settleScroll(grp, sheet)
	}
}

func (p *Page) cardHeight(grp group, row, w int) int {
	if row == len(grp.questions) {
		return 3
	}
	return p.measureCard(grp.from, row+1, grp.questions[row], cardInnerW(w))
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.editor.SetVisualLines(visualLinesEnabled(s))
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func kindTone(kind string, openCount int) string {
	switch {
	case kind == KindMyQuestion:
		return "cyan"
	case kind == KindOffScreen:
		return "muted"
	case openCount > 0:
		return "amber"
	}
	return "emerald"
}

func emptyText(filter string) string {
	if filter == filterOffScreen {
		return "Nothing was read off a screen."
	}
	return "No " + filter + " questions."
}

func sectionCounts(groups []group, kind string) (items, open int) {
	for _, g := range groups {
		if g.kind == kind {
			items += len(g.questions)
			open += g.openCount
		}
	}
	return items, open
}

func sectionHeaderField(kind string, items, open int) value.Field {
	title := SectionTitle(kind)
	if kind == KindOffScreen {
		return declarative.Toned("secLabel", fmt.Sprintf("▸ %s (%d)", title, items), "muted")
	}
	if kind == KindMyQuestion {
		tone := "cyan"
		if items == 0 {
			tone = "muted"
		}
		return declarative.Toned("secLabel", fmt.Sprintf("▸ %s (%d)", title, items), tone)
	}
	if open > 0 {
		return declarative.Toned("secLabel", fmt.Sprintf("▸ %s (%d open)", title, open), "amber")
	}
	return declarative.Toned("secLabel", fmt.Sprintf("▸ %s (%d)", title, items), "muted")
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	splitSections := s.Flag("ui.questions_split_sections", true)
	groups := groupQuestions(p.filter, s)
	p.groupsData = groups
	counts := map[string][2]int{}
	for _, k := range []string{KindForMe, KindMyQuestion, KindOffScreen} {
		items, open := sectionCounts(groups, k)
		counts[k] = [2]int{items, open}
	}
	lines := make([]declarative.Line, len(groups))
	for i, g := range groups {
		g := g
		var rec domain.Record
		if len(g.questions) > 0 {
			rec = g.questions[0]
		}
		sec := ""
		if splitSections {
			sec = g.kind
		}
		lines[i] = declarative.Line{
			Key: g.id, Section: sec, Heading: splitSections, Height: groupLines, Record: rec,
			Values: func() []value.Field { return p.groupFields(g, counts[g.kind][0], counts[g.kind][1]) },
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return p.pageValues(s, groups, splitSections, counts[KindForMe][0], counts[KindMyQuestion][0])
		},
	}
}

func (p *Page) groupFields(g group, items, open int) []value.Field {
	starred := slices.ContainsFunc(g.questions, func(q domain.Record) bool { return q.BoolProp("starred") })
	dot, dotTone := "✓", "emerald"
	switch {
	case g.kind == KindMyQuestion:
		dot, dotTone = "◇", "cyan"
	case g.kind == KindOffScreen:
		dot, dotTone = "·", "muted"
	case g.openCount > 0:
		dot, dotTone = "●", "amber"
	}
	meta := fmt.Sprintf("%d open/%d", g.openCount, len(g.questions))
	switch {
	case g.kind == KindMyQuestion && g.openCount == 0:
		meta = fmt.Sprintf("%d Q&A", len(g.questions))
	case g.kind == KindOffScreen:
		meta = fmt.Sprintf("%d read", len(g.questions))
	case g.kind != KindMyQuestion && batchGroupSummary(g) != "":
		meta = fmt.Sprintf("%s · %d open", batchGroupSummary(g), g.openCount)
	}
	if dc := p.draftCount(g); dc > 0 {
		meta += fmt.Sprintf(" · ✎%d", dc)
	}
	w, _ := p.host.Size()
	side, _, _ := split(render.Rect{W: max(w, p.lastW, 30), H: 10})
	tagPill := " " + KindTag(g.kind) + " "
	return []value.Field{
		sectionHeaderField(g.kind, items, open),
		declarative.Flag("starred", starred), declarative.Toned("dot", dot, dotTone), declarative.Text("title", g.title),
		declarative.Flag("showTag", runewidth.StringWidth(tagPill) <= max(side.W-3-render.StarGutterWidth-2, 0)),
		declarative.Text("tagPill", tagPill), declarative.Text("tagTone", kindTone(g.kind, g.openCount)), declarative.Text("meta", meta),
	}
}

func (p *Page) pageValues(s page.Snapshot, groups []group, splitSections bool, forMeItems, myItems int) []value.Field {
	w, h := p.host.Size()
	side, sheet, _ := split(render.Rect{W: max(w, p.lastW, 30), H: max(h, p.lastH, 10)})
	sw, pw, fx := side.W-3, sheet.W-4, 0
	fitPill := func(label string) bool {
		if n := runewidth.StringWidth(" " + label + " "); fx+n <= sw {
			fx += n + 1
			return true
		}
		return false
	}
	fields := []value.Field{
		declarative.Flag("groupsFocus", p.groupsFocus),
		declarative.Flag("showFocusHdr", runewidth.StringWidth(" QUESTION GROUPS · FOCUSED ") <= sw),
		declarative.Flag("pillOpen", fitPill("Open")), declarative.Flag("fltOpen", p.filter == "open"),
		declarative.Flag("pillAll", fitPill("All")), declarative.Flag("fltAll", p.filter == "all"),
		declarative.Flag("pillDone", fitPill("Done")), declarative.Flag("fltDone", p.filter == "answered"),
		declarative.Flag("pillOff", fitPill("Off screen")), declarative.Flag("fltOff", p.filter == filterOffScreen),
		declarative.Text("emptyText", emptyText(p.filter)),
	}
	if splitSections && len(groups) > 0 && ((forMeItems > 0) != (myItems > 0)) && len(groups)*groupLines+4 <= max(0, side.H-groupsTop-1) {
		head, empty := SectionTitle(KindForMe), "All caught up"
		if forMeItems > 0 {
			head, empty = SectionTitle(KindMyQuestion), "No logged Q&As yet"
		}
		fields = append(fields, declarative.Flag("hasSiblingEmpty", true), declarative.Text("siblingHead", fmt.Sprintf("▸ %s (0)", head)), declarative.Text("siblingEmpty", empty))
	}
	grp, ok := p.active(groups)
	if !ok {
		return fields
	}
	drafted, title := p.draftCount(grp), render.Truncate("? "+grp.title, max(pw-42, 16))
	hx := runewidth.StringWidth(title) + 1
	badge := func(label string, minRem int) string {
		if label == "" || hx >= pw-minRem {
			return ""
		}
		if pill := " " + label + " "; hx+runewidth.StringWidth(pill) <= pw {
			hx += runewidth.StringWidth(pill) + 1
			return pill
		}
		return ""
	}
	kindPill := badge(KindTag(grp.kind), 10)
	var batchPill, taskPill, panePill string
	if bsum := batchGroupSummary(grp); bsum != "" {
		batchPill = badge("["+bsum+"]", 12)
	}
	if tl := s.TaskTitle(grp.taskID); tl != "" {
		taskPill = badge("◆ "+render.Truncate(tl, 20), 12)
	}
	if pl := s.PaneTitle(grp.paneID); pl != "" {
		panePill = badge("▸ "+render.Truncate(pl, 16), 10)
	}
	summary := fmt.Sprintf("%d question(s) in group · %d open · %d drafted", len(grp.questions), grp.openCount, drafted)
	if grp.kind == KindMyQuestion {
		summary = fmt.Sprintf("%d logged Q&A(s) · owner question log · %d drafted", len(grp.questions), drafted)
	}
	foot := "j/k move · i/enter answer inline · 1-9/h/l pick choice · tab next Q · S / ctrl+s submit all · c clear draft · x dismiss · f filter"
	if grp.batchID != "" {
		foot = "j/k move · i/enter answer · 1-9 pick · B batch form · S / ctrl+s submit batch · c clear · f filter"
	}
	if p.editing {
		summary = "INSERT · typing answer inline · Tab next question · alt+enter newline · ctrl+s submit all"
		foot = "INSERT · tab next Q · shift+tab prev Q · alt+enter newline · enter/esc save draft · ctrl+s submit all"
	}
	return append(fields,
		declarative.Text("sheetTitle", title), declarative.Text("sheetKindPill", kindPill),
		declarative.Text("sheetKindTone", kindTone(grp.kind, grp.openCount)), declarative.Text("sheetBatchPill", batchPill),
		declarative.Text("sheetTaskPill", taskPill), declarative.Text("sheetPanePill", panePill),
		declarative.Text("summary", summary), declarative.Text("foot", foot),
	)
}

func (p *Page) paintGroupHit(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.groupsData) {
		at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "page", Kind: "group", ID: p.groupsData[at.Line].id, Index: at.Line})
	}
}

func (p *Page) paintGroupsScroll(at declarative.Place) {
	if len(p.groupsData) == 0 {
		return
	}
	c := p.host.Facts(at.Snapshot).Cursor
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W-1, at.Rect.Y, c.ViewTop, c.ViewBottom-c.ViewTop+1, len(p.groupsData), at.Canvas.Palette, at.Canvas.Palette.Surface)
}

func (p *Page) paintCards(at declarative.Place) {
	grp, ok := p.active(p.groupsData)
	if !ok {
		return
	}
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	px, pw, py, bottomY := at.Rect.X, at.Rect.W, at.Rect.Y, at.Rect.Y+at.Rect.H
	drafted, totalItems := p.draftCount(grp), len(grp.questions)+1
	cur, rendered := p.items.At(totalItems), 0
	for i := p.items.Top(); i < totalItems; i++ {
		h := p.cardHeight(grp, i, pw)
		full := h
		if py+3 > bottomY || (py+h > bottomY && i != cur) {
			break
		}
		if py+h > bottomY {
			h = bottomY - py
		}
		rendered++
		focused, cardRect, itemID := !p.groupsFocus && c.Live && i == cur, render.Rect{X: px, Y: py, W: pw, H: h}, "submit"
		if i < len(grp.questions) {
			itemID = grp.questions[i].ID
		}
		c.Screen.AddHit(render.HitZone{Rect: cardRect, Scope: "page", Kind: "item", ID: itemID, Index: i})
		if i == len(grp.questions) {
			drawSubmitCard(c, cardRect, drafted, len(grp.questions), focused)
		} else if h < full {
			p.drawCutCard(c, s, cardRect, full, p.offset(grp, i), i+1, grp.questions[i], focused)
		} else {
			p.drawCard(c, s, cardRect, i+1, grp.questions[i], focused)
		}
		py += h + 1
	}
	c.Screen.DrawScrollBadge(px+pw, at.Rect.Y-3, p.items.Top(), rendered, totalItems, pal, pal.Bg)
}

func detailsOf(s page.Snapshot, pills refpill.Set, q domain.Record, w int) []view.RichLine {
	details := q.StringProp("details")
	if strings.TrimSpace(details) == "" {
		return nil
	}
	return view.Rich(s, pills, details, w)
}

func (p *Page) measureCard(s page.Snapshot, num int, q domain.Record, innerW int) int {
	titleLines := render.Wrap(FullText(q), p.titleWidth(num, q, innerW))
	h := 2 + max(1, len(titleLines)) + len(detailsOf(s, refpill.For(s), q, innerW)) + len(choices(q)) + 1 + p.answerHeight(q, innerW)
	return max(5, h)
}

func (p *Page) answerHeight(q domain.Record, innerW int) int {
	editing := p.editing && p.editID == q.ID
	ansText := p.drafts[q.ID]
	if editing {
		wrapped, _, _ := render.WrapInput(p.editor.String(), p.editor.Cursor(), max(innerW-4, 10))
		return max(2, min(len(wrapped), 6))
	}
	if ansText == "" {
		ansText = q.StringProp("answer")
	}
	return max(1, min(len(render.Wrap(ansText, max(innerW-4, 10))), 6))
}

func (p *Page) drawCard(c page.Canvas, s page.Snapshot, box render.Rect, num int, q domain.Record, focused bool) {
	pal := c.Palette
	editing, draft, saved, st := p.editing && p.editID == q.ID, p.drafts[q.ID], q.StringProp("answer"), q.StringProp("status")
	bg, border := pal.Surface, pal.Border
	if st == "open" && draft == "" && IsForMe(q) {
		border = pal.Amber
	}
	if draft != "" {
		border = pal.Cyan
	}
	if focused {
		bg, border = pal.FocusBg, pal.Focus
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

	x, iw, y, maxY := box.X+2, max(box.W-4, 10), box.Y+1, box.Y+box.H-1
	badgeBG := pal.SemanticColor(st)
	if editing {
		badgeBG = pal.Emerald
	} else if strings.TrimSpace(draft) != "" {
		badgeBG = pal.Cyan
	}
	bx := c.Screen.DrawBadge(x, y, x+iw, fmt.Sprintf("Q%d", num), pal.Bg, pal.Accent, true) + 1
	bx = c.Screen.DrawBadge(bx, y, x+iw, p.badgeLabel(q), pal.Bg, badgeBG, true) + 1
	if bb := domain.BatchBadge(q); bb != "" {
		bx = c.Screen.DrawBadge(bx, y, x+iw, bb, pal.Bg, pal.Violet, true) + 1
	}

	firstW := max(x+iw-bx, 10)
	if titleLines := render.Wrap(FullText(q), firstW); len(titleLines) > 0 && y < maxY {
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

	pills := refpill.For(s)
	for _, line := range detailsOf(s, pills, q, iw) {
		if y >= maxY {
			break
		}
		line.Draw(c.Screen, x, y, iw, pills, refpill.Look{FG: pal.TextDim, BG: bg}, pal)
		y++
	}

	opts, recChoice, activeAns := choices(q), q.StringProp("recommended"), draft
	if activeAns == "" {
		activeAns = saved
	}
	for ci, ch := range opts {
		if y >= maxY-1 {
			break
		}
		marker, fg, attrs := "○", pal.TextDim, vt.Attr(0)
		if ch == activeAns {
			marker, fg, attrs = "●", pal.Emerald, vt.AttrBold
		}
		line := fmt.Sprintf(" %s %d. %s", marker, ci+1, ch)
		if recChoice != "" && ch == recChoice {
			line += "  ★ recommended"
		}
		c.Screen.DrawTruncated(x, y, iw, line, fg, bg, attrs)
		y++
	}
	if y >= maxY {
		return
	}

	ansLabel := "Answer:"
	switch {
	case editing:
		ansLabel = "Answer (INSERT · Tab next · ctrl+s submit):"
	case draft != "":
		ansLabel = "Drafted answer (pending ctrl+s submit):"
	case saved != "" && IsMyQuestion(q):
		ansLabel = "Logged answer (i/enter to revise):"
	case saved != "":
		ansLabel = "Submitted answer (i/enter to revise):"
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
		scrollRow := max(0, curRow-remH+1)
		for row := 0; row < remH && scrollRow+row < len(wrapped); row++ {
			c.Screen.DrawText(x+1, y+row, edW, wrapped[scrollRow+row], pal.Amber, pal.Bg, vt.AttrBold)
		}
		c.Screen.SetCursor(x+1+min(curCol, edW-1), y+(curRow-scrollRow), true)
		return
	}

	displayText, displayFG := draft, pal.Cyan
	if displayText == "" {
		displayText, displayFG = saved, pal.Emerald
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
	bg, border, fg := pal.Surface, pal.Border, pal.Muted
	if drafted > 0 {
		border, fg = pal.Emerald, pal.Emerald
	}
	if focused {
		bg, border, fg = pal.FocusBg, pal.Focus, pal.Text
	}
	c.Screen.DrawBox(box, border, bg, true)
	label := fmt.Sprintf("○ No drafted answers yet (0 / %d) — answer questions above then press S / ctrl+s", total)
	if drafted > 0 {
		label = fmt.Sprintf("✓ Submit All Drafted Answers (%d / %d)  ·  Enter / S / ctrl+s", drafted, total)
	}
	c.Screen.DrawTruncated(box.X+2, box.Y+1, max(box.W-4, 10), label, fg, bg, vt.AttrBold)
}
