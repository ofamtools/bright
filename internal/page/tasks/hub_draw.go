package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

type hubLine struct {
	owner     int
	starred   bool
	prefix    string
	prefixCol vt.Color
	prefixB   bool
	text      string
	textCol   vt.Color
	textAttr  vt.Attr
	tag       string
	tagCol    vt.Color
	meta      string
}

func stepGlyph(status string, pal render.Palette) (string, vt.Color) {
	switch status {
	case "passed", "done", "merged":
		return "✓ ", pal.Emerald
	case "running", "working", "active", "waiting":
		return "● ", pal.Amber
	case "review", "gate_api":
		return "◉ ", pal.Cyan
	case "failed", "blocked", "cancelled":
		return "✗ ", pal.Rose
	default:
		return "○ ", pal.Muted
	}
}

func (p *Page) hubLines(r domain.Record, w int, pal render.Palette, s page.Snapshot) []hubLine {
	prop := r.StringProp
	detailed := p.hubTab != 0
	switch r.Kind {
	case "turn":
		var lines []hubLine
		parts := []struct {
			label, text string
			lCol, tCol  vt.Color
			tAttr       vt.Attr
		}{
			{"[You] ", prop("prompt"), pal.Cyan, pal.Text, vt.AttrBold},
			{"[Agent · " + cmp.Or(prop("harness"), "agent") + "] ", prop("response"), pal.Emerald, pal.TextDim, 0},
		}
		for _, part := range parts {
			if part.text == "" {
				continue
			}
			if p.expandedTurns[r.ID] {
				for li, wl := range render.Wrap(part.text, max(10, w-len([]rune(part.label)))) {
					pref, pCol, pB := "  ", pal.Muted, false
					if li == 0 {
						pref, pCol, pB = part.label, part.lCol, true
					}
					lines = append(lines, hubLine{prefix: pref, prefixCol: pCol, prefixB: pB, text: wl, textCol: part.tCol, textAttr: part.tAttr})
				}
			} else {
				first := strings.SplitN(part.text, "\n", 2)[0]
				lines = append(lines, hubLine{prefix: part.label, prefixCol: part.lCol, prefixB: true, text: first, textCol: part.tCol, textAttr: part.tAttr})
			}
		}
		if len(lines) == 0 {
			lines = append(lines, hubLine{text: r.Title(), textCol: pal.Text})
		}
		if detailed {
			pref, pCol := "  ", pal.Muted
			if r.BoolProp("unread") {
				pref, pCol = "● ", pal.Amber
			}
			st := prop("status")
			meta := s.PaneTitle(prop("paneId"))
			if meta != "" {
				meta = "· " + meta
			}
			lines = append(lines, hubLine{prefix: pref, prefixCol: pCol, prefixB: true, tag: st, tagCol: pal.SemanticColor(st), meta: meta})
		}
		return lines
	case "pane":
		status := "exited"
		if lp, ok := livePaneByID(r.ID, s); ok && lp.BoolProp("alive") {
			status = lp.StringProp("runStatus")
		}
		meta := strings.TrimSpace(prop("harness") + " " + prop("model"))
		lines := []hubLine{{
			prefix: "▸ ", prefixCol: pal.SemanticColor(status), prefixB: true,
			text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
			tag: "[" + status + "]", tagCol: pal.SemanticColor(status), meta: meta,
		}}
		if detailed && prop("cwd") != "" {
			lines = append(lines, hubLine{prefix: "  ", prefixCol: pal.Muted, text: prop("cwd"), textCol: pal.Muted})
		}
		if status != "exited" {
			tail := s.RecentLines(r.ID, 4)
			if len(tail) == 0 {
				lines = append(lines, hubLine{prefix: "  │ ", prefixCol: pal.Border, text: "(awaiting agent output…)", textCol: pal.Muted, textAttr: vt.AttrItalic})
			} else {
				if !detailed {
					tail = tail[len(tail)-1:]
				}
				for _, tl := range tail {
					lines = append(lines, hubLine{prefix: "  │ ", prefixCol: pal.Border, text: tl, textCol: pal.TextDim})
				}
			}
		}
		return lines
	case "lane", "run":
		st := cmp.Or(prop("laneStatus"), prop("status"))
		pref, pCol := "∥ ", pal.Cyan
		if r.Kind == "run" {
			pref, pCol = "⟳ ", pal.Blue
		}
		if prop("parentId") != "" {
			pref, pCol = "  └ ", pal.Muted
		}
		meta := strings.TrimSpace(prop("currentStep") + " " + prop("branch"))
		lines := []hubLine{{
			prefix: pref, prefixCol: pCol, prefixB: prop("parentId") == "",
			text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
			tag: st, tagCol: pal.SemanticColor(st), meta: meta,
		}}
		if detailed {
			for _, stLog := range parseStepLogs(r) {
				sg, sc := stepGlyph(stLog.Status, pal)
				lines = append(lines, hubLine{prefix: "  " + sg, prefixCol: sc, text: stLog.Name, textCol: pal.TextDim, tag: stLog.Status, tagCol: sc})
			}
			if id := hubPaneID(r); id != "" {
				lines = append(lines, hubLine{prefix: "  ▸ ", prefixCol: pal.Cyan, text: s.PaneTitle(id), textCol: pal.Cyan})
			}
			for wt := range s.Records("worktree") {
				if wt.ID == prop("worktreeId") || wt.StringProp("runId") == r.ID || (prop("taskId") != "" && wt.StringProp("taskId") == prop("taskId")) {
					lines = append(lines, hubLine{prefix: "  ⎇ ", prefixCol: pal.Muted, text: strings.TrimSpace(wt.StringProp("branch") + " " + wt.StringProp("path")), textCol: pal.Muted})
				}
			}
		}
		return lines
	}
	icon, nColName := s.Style(r.Kind)
	nCol := pal.SemanticColor(nColName)
	prefix := icon + " "
	prefixW := runewidth.StringWidth(prefix)
	st := prop("status")
	lines := []hubLine{{
		prefix: prefix, prefixCol: nCol, prefixB: true,
		text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
		tag: st, tagCol: pal.SemanticColor(st),
	}}
	titleTrim := strings.TrimSpace(r.Title())
	detail := ""
	for _, cand := range []string{
		prop("path"), prop("details"), prop("summary"),
		prop("url"), prop("body"), prop("answer"), prop("code"),
	} {
		if str := strings.TrimSpace(cand); str != "" && str != titleTrim {
			detail = str
			break
		}
	}
	if detail == "" {
		titleCap := max(8, w-prefixW)
		if st != "" {
			titleCap = max(8, titleCap-runewidth.StringWidth(st)-2)
		}
		if fallback := strings.TrimSpace(cmp.Or(prop("path"), prop("url"))); fallback != "" && runewidth.StringWidth(fallback) > titleCap {
			detail = fallback
		}
	}
	if detail != "" {
		indent := strings.Repeat(" ", prefixW)
		detailW := max(8, w-prefixW)
		var wrapped []string
		for _, wl := range render.Wrap(detail, detailW) {
			if strings.TrimSpace(wl) != "" {
				wrapped = append(wrapped, wl)
			}
		}
		maxLines := 4
		if detailed {
			maxLines = 12
		}
		if len(wrapped) > maxLines {
			last := wrapped[maxLines-1]
			if runewidth.StringWidth(last)+1 > detailW {
				last = runewidth.Truncate(last, detailW, "…")
			} else {
				last += "…"
			}
			wrapped = append(wrapped[:maxLines-1], last)
		}
		for _, wl := range wrapped {
			lines = append(lines, hubLine{
				prefix: indent, prefixCol: pal.Muted,
				text: wl, textCol: pal.Muted,
			})
		}
	}
	return lines
}

type hubLayout struct {
	x, w        int
	hdrLines    []string
	maxHdrLines int
	firstW      int
	tabY        int
	listY       int
	bottom      int
	dotsY       int
	dotRows     int
	hasDivider  bool
	filterBar   bool
	pager       bool
	avail       int
	composerTop int
}

func (p *Page) composerTop(r render.Rect, t domain.Record) int {
	w := r.W - 4
	if w < 6 || r.H < 3 {
		return r.Y + r.H
	}
	text := p.hubDrafts[t.ID]
	cursor := len([]rune(text))
	if p.composing != "" {
		text = p.hubBuf.String()
		cursor = p.hubBuf.Cursor()
	}
	textW := max(4, w-3)
	lines, _, _ := render.WrapInput(text, cursor, textW)
	maxLines := 4
	if r.H >= 24 {
		maxLines = 5
	}
	overhead := 2
	if r.H >= 6 {
		overhead = 3
	}
	height := min(maxLines, len(lines), max(1, r.H-overhead))
	return r.Y + r.H - height - overhead
}

func (p *Page) hubMetrics(r render.Rect, t domain.Record, pages int, s page.Snapshot) (hubLayout, bool) {
	if r.W < 6 || r.H < 3 {
		return hubLayout{}, false
	}
	x, y, w := r.X+3, r.Y, r.W-4
	status := t.StringProp("status")
	prio := t.StringProp("priority")
	pillReserve := len(status) + len(prio) + 12
	firstW := max(8, w-pillReserve-2)
	fullTitle := cmp.Or(t.TaskBody(), t.Title())
	hdrLines, _, _ := render.WrapCells(fullTitle, 0, firstW)
	maxHdrLines := min(len(hdrLines), max(1, min(4, r.H/4)))
	tabY := y + maxHdrLines
	listY := tabY + 1
	compTop := p.composerTop(r, t)
	if compTop <= listY {
		return hubLayout{
			x: x, w: w, hdrLines: hdrLines, maxHdrLines: maxHdrLines,
			firstW: firstW, tabY: tabY, composerTop: compTop,
		}, false
	}
	bottom := compTop
	dotRows := inlineDotRows(t, s)
	dotsY := bottom
	if dotRows > 0 && bottom-listY > dotRows+3 {
		dotsY = bottom - dotRows
		bottom = dotsY - 1
	} else {
		dotRows = 0
	}
	hasDivider := bottom-listY >= 4
	if hasDivider {
		listY++
	}
	filterBar := p.hasPages() && bottom-listY >= 4 && s.Flag("ui.tasks_hub_filter_bar", true)
	if filterBar {
		listY++
	}
	pager := pages > 1 && bottom-listY >= 2
	if pager {
		bottom--
	}
	return hubLayout{
		x: x, w: w, hdrLines: hdrLines, maxHdrLines: maxHdrLines,
		firstW: firstW, tabY: tabY, listY: listY, bottom: bottom,
		dotsY: dotsY, dotRows: dotRows, hasDivider: hasDivider, filterBar: filterBar, pager: pager,
		avail: max(1, bottom-listY), composerTop: compTop,
	}, true
}

func (p *Page) buildHubLines(taskID string, w, avail int, groups hubGroups, pal render.Palette, s page.Snapshot) (lines []hubLine, thread domain.Ref, rowCount, first, last int) {
	spaced := avail >= 14
	secHeads := []struct {
		sym, title string
		col        vt.Color
	}{
		{"∥ ", "LANES & RUNS", pal.Cyan},
		{"▸ ", "AGENT PANES", pal.Blue},
		{"▤ ", "ARTIFACTS & QUESTIONS", pal.Emerald},
		{"≡ ", "AGENT THREAD", pal.Accent},
	}
	emptyHints := []string{
		"No lanes or runs yet — r run pipeline",
		"No panes attached — a dispatch · m prompt",
		"No artifacts captured yet",
		"No agent messages yet — m compose",
	}
	var refs []domain.Ref
	open := p.pageOf(taskID, groups, s)
	row := 0
	for i, rs := range p.sections(taskID, groups, s) {
		if p.hubTab != 0 && p.hubTab != i+1 {
			continue
		}
		if p.hubTab == 0 && len(lines) > 0 && spaced {
			lines = append(lines, hubLine{owner: -1})
		}
		if len(rs) == 0 {
			if p.hubTab == threadTab && len(groups[i]) > 0 {
				emptyHints[i] = "No threads from these panes — f change panes"
			}
			lines = append(lines, hubLine{owner: -1, text: emptyHints[i], textCol: pal.Muted, textAttr: vt.AttrItalic})
			continue
		}
		if p.hubTab == 0 {
			h := secHeads[i]
			total := len(groups[i])
			shown := len(rs)
			fold := "▾ "
			titleTxt := fmt.Sprintf("%s (%d)", h.title, total)
			if shown < total {
				fold = "▸ "
				titleTxt = fmt.Sprintf("%s (%d/%d · E expand)", h.title, shown, total)
			} else if p.hubExpandedSec[i] && total > 4 {
				titleTxt = fmt.Sprintf("%s (%d · E collapse)", h.title, total)
			}
			lines = append(lines, hubLine{
				owner: -1, prefix: fold + h.sym, prefixCol: h.col, prefixB: true,
				text: titleTxt, textCol: h.col, textAttr: vt.AttrBold,
			})
		}
		for ri, rec := range rs {
			if p.hubTab == 4 && ri > 0 && spaced {
				lines = append(lines, hubLine{owner: -1})
			}
			if ln, ok := open.heading(row, pal, s); ok {
				lines = append(lines, ln)
			}
			refs = append(refs, rec.Ref())
			recStarred := s.Starred(rec)
			for li, ln := range p.hubLines(rec, max(8, w-render.StarGutterWidth), pal, s) {
				ln.owner = row
				if li == 0 && recStarred {
					ln.starred = true
					ln.textCol, ln.textAttr = render.StarredText(true, ln.textCol, ln.textAttr, pal)
				}
				lines = append(lines, ln)
			}
			row++
		}
	}
	cur := clamp(p.hubIdx, row)
	if len(refs) > 0 {
		thread = refs[cur]
	}
	for i, ln := range lines {
		if ln.owner == cur {
			first = i
			break
		}
	}
	last = first
	for last+1 < len(lines) && lines[last+1].owner == cur {
		last++
	}
	return lines, thread, row, first, last
}

func (p *Page) drawHub(c page.Canvas, r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	if r.W < 6 || r.H < 3 {
		return
	}
	pal := c.Palette
	x, y, w := r.X+3, r.Y, r.W-4
	active := p.hubFocused(s) && c.Live
	border := pal.Border
	if active {
		border = pal.Focus
	}
	c.Screen.DrawVLine(r.X, r.Y, r.H, border, pal.Bg)

	status := t.StringProp("status")
	prio := t.StringProp("priority")
	tGlyph, tColName := s.Style("task")
	tCol := pal.SemanticColor(tColName)
	if status == "done" {
		tGlyph, tCol = "✓", pal.Muted
	} else if status == "in_progress" {
		tGlyph = "●"
	}
	maxX := x + w
	open := p.pageOf(t.ID, groups, s)
	lay, hasList := p.hubMetrics(r, t, open.count(), s)
	for hi := 0; hi < lay.maxHdrLines; hi++ {
		if hi == 0 {
			hx := c.Screen.DrawText(x, y, 2, tGlyph+" ", tCol, pal.Bg, vt.AttrBold)
			hx = c.Screen.DrawText(hx, y, lay.firstW, lay.hdrLines[0], pal.Text, pal.Bg, vt.AttrBold) + 2
			if status != "" && hx < maxX-4 {
				hx = c.Screen.DrawBadge(hx, y, maxX, "["+status+"]", pal.Bg, pal.SemanticColor(status), true) + 1
			}
			if prio != "" && hx < maxX-2 {
				c.Screen.DrawBadge(hx, y, maxX, "["+prio+"]", pal.Bg, pal.SemanticColor(prio), true)
			}
		} else {
			if hi == lay.maxHdrLines-1 && lay.maxHdrLines < len(lay.hdrLines) {
				c.Screen.DrawTruncated(x+2, y, max(8, w-2), lay.hdrLines[hi]+"…", pal.Text, pal.Bg, vt.AttrBold)
			} else {
				c.Screen.DrawText(x+2, y, max(8, w-2), lay.hdrLines[hi], pal.Text, pal.Bg, vt.AttrBold)
			}
		}
		y++
	}

	labels := []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"}
	if w >= 48 {
		for i, g := range groups {
			labels[i+1] += fmt.Sprintf("(%d)", len(g))
		}
	}
	gap := 2
	if w < 62 {
		gap = 1
	}
	tx := x
	for i, lbl := range labels {
		if tx >= maxX {
			break
		}
		if i == p.hubTab {
			tabBG := pal.Cyan
			if active && p.composing == "" {
				tabBG = pal.Focus
			}
			tx = c.Screen.DrawBadge(tx, y, maxX, "["+lbl+"]", pal.Bg, tabBG, true) + 1
		} else {
			fg := pal.Muted
			if i > 0 && len(groups[i-1]) > 0 {
				fg = pal.TextDim
			}
			tx = c.Screen.DrawTruncated(tx, y, max(0, maxX-tx), lbl, fg, pal.Bg, 0) + gap
		}
	}
	y++
	p.drawHubComposer(c, r, t, s)
	if !hasList {
		return
	}
	if lay.hasDivider {
		c.Screen.DrawHLine(x, y, w, pal.Border, pal.Bg)
		y++
	}

	if lay.filterBar {
		p.drawFilterBar(c, x, y, w, t.ID, groups[artifactTab-1], s)
		y++
	}
	if lay.pager {
		p.drawPager(c, x, lay.bottom, w, open)
	}

	lines, thread, rowCount, first, last := p.buildHubLines(t.ID, w, lay.avail, groups, pal, s)
	curHubIdx := clamp(p.hubIdx, rowCount)
	replyAt, replyBox := last+1, render.Rect{X: x + render.StarGutterWidth, W: w - render.StarGutterWidth, H: lay.avail - 2}
	replyH := c.Inset.Height(thread, replyBox.W, replyBox.H)
	for range replyH {
		lines = slices.Insert(lines, replyAt, hubLine{owner: -1})
		last++
	}
	scrollKey := fmt.Sprintf("hub:%s:%d", t.ID, p.hubTab)
	start := p.hubScrolls[scrollKey]
	if curHubIdx == 0 && first <= 2 {
		start = 0
	} else {
		if first < start {
			start = first
		}
		if last >= start+lay.avail {
			start = min(first, last-lay.avail+1)
		}
	}
	if replyH > 0 {
		start = max(start, last-lay.avail+1)
	}
	start = max(0, min(start, max(0, len(lines)-lay.avail)))

	rendered := 0
	for j := start; j < len(lines) && y < lay.bottom; j++ {
		ln := lines[j]
		rendered++
		if j == replyAt && replyH > 0 {
			replyBox.Y = y
			c.Inset.Draw(thread, replyBox)
		}
		bg := pal.Bg
		focusedRow := active && ln.owner >= 0 && ln.owner == curHubIdx && p.composing == ""
		if focusedRow {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: w + 1, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(x-1, y, 1, "▌", pal.Focus, bg, vt.AttrBold)
		}
		cx := x
		if ln.owner >= 0 {
			cx = c.Screen.DrawStarGutter(cx, y, ln.starred, bg, pal)
		}
		if ln.prefix != "" && cx < maxX {
			var pAttr vt.Attr
			if ln.prefixB {
				pAttr = vt.AttrBold
			}
			cx = c.Screen.DrawTruncated(cx, y, maxX-cx, ln.prefix, ln.prefixCol, bg, pAttr)
		}
		if ln.text != "" && cx < maxX {
			tCol := ln.textCol
			if tCol.IsDefault() {
				tCol = pal.Text
			}
			reserve := 0
			if ln.tag != "" {
				reserve += len([]rune(ln.tag)) + 2
			}
			tW := maxX - cx
			if reserve > 0 && tW-reserve >= 12 {
				tW -= reserve
			}
			cx = c.Screen.DrawTruncated(cx, y, tW, ln.text, tCol, bg, ln.textAttr)
		}
		if ln.tag != "" && cx+2 < maxX {
			if ln.text != "" {
				cx += 2
			}
			cx = c.Screen.DrawTruncated(cx, y, maxX-cx, ln.tag, ln.tagCol, bg, vt.AttrBold)
		}
		if ln.meta != "" && cx+2 < maxX {
			if ln.text != "" || ln.tag != "" {
				cx += 2
			}
			c.Screen.DrawTruncated(cx, y, maxX-cx, ln.meta, pal.Muted, bg, 0)
		}
		y++
	}
	if len(lines) > lay.avail {
		c.Screen.DrawScrollBadge(maxX, r.Y+1, start, rendered, len(lines), pal, pal.Bg)
	}
	if lay.dotRows > 0 {
		c.Screen.DrawHLine(x, lay.dotsY-1, w, pal.Border, pal.Bg)
		drawInlineDots(c.Screen, x, lay.dotsY, w, lay.dotRows, t, pal.Bg, pal, s)
	}
}

func (p *Page) drawHubComposer(c page.Canvas, r render.Rect, t domain.Record, s page.Snapshot) {
	x, w := r.X+3, r.W-4
	if w < 6 || r.H < 3 {
		return
	}
	pal := c.Palette
	text := p.hubDrafts[t.ID]
	cursor := len([]rune(text))
	composing := p.composing != ""
	if composing {
		text = p.hubBuf.String()
		cursor = p.hubBuf.Cursor()
	}
	textW := max(4, w-3)
	lines, row, column := render.WrapInput(text, cursor, textW)
	maxLines := 4
	if r.H >= 24 {
		maxLines = 5
	}
	hasRule := r.H >= 6
	overhead := 2
	if hasRule {
		overhead = 3
	}
	height := min(maxLines, len(lines), max(1, r.H-overhead))
	y := r.Y + r.H - height - overhead
	if hasRule {
		ruleCol := pal.Border
		if composing {
			ruleCol = pal.Focus
		}
		c.Screen.DrawHLine(x, y, w, ruleCol, pal.Bg)
		y++
	}
	c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: height + 2}, ' ', pal.Text, pal.Surface, 0)
	maxX := x + w
	var hx int
	if composing {
		hx = c.Screen.DrawBadge(x, y, maxX, "INSERT · FOCUSED", pal.Bg, pal.Focus, true) + 1
		hint := "enter send · alt+enter newline · esc save draft"
		if len([]rune(text)) > 0 {
			hint = fmt.Sprintf("%d chars · %s", len([]rune(text)), hint)
		}
		c.Screen.DrawTruncated(hx, y, max(0, maxX-hx), hint, pal.Muted, pal.Surface, 0)
	} else {
		hx = c.Screen.DrawBadge(x, y, maxX, "NORMAL", pal.Cyan, pal.SurfaceHi, true) + 1
		hint := "m compose · W target"
		if len([]rune(text)) > 0 {
			hint = fmt.Sprintf("draft (%d chars) · %s", len([]rune(text)), hint)
		}
		c.Screen.DrawTruncated(hx, y, max(0, maxX-hx), hint, pal.Muted, pal.Surface, 0)
	}
	start := max(0, row-height+1)
	if text == "" {
		c.Screen.DrawTruncated(x, y+1, w, "> Type prompt for agent… (m compose, alt+enter newline)", pal.Muted, pal.Surface, vt.AttrItalic)
		if composing {
			c.Screen.SetCursor(x+2, y+1, true)
		}
	} else {
		for i := 0; i < height; i++ {
			pref := "  "
			if start+i == 0 {
				pref = "> "
			}
			c.Screen.DrawText(x, y+i+1, 2, pref, pal.Cyan, pal.Surface, vt.AttrBold)
			c.Screen.DrawTruncated(x+2, y+i+1, max(0, w-2), lines[start+i], pal.Text, pal.Surface, 0)
		}
		if composing {
			c.Screen.SetCursor(x+2+min(column, max(0, textW-1)), y+1+row-start, true)
		}
	}
	tgt := p.hubTarget(t, s)
	tgtCol := pal.Cyan
	if strings.Contains(tgt, "(exited)") {
		tgtCol = pal.Rose
	} else if strings.HasPrefix(tgt, "New ") {
		tgtCol = pal.Amber
	}
	tx := c.Screen.DrawText(x, r.Y+r.H-1, min(8, w), "Target: ", pal.Muted, pal.Surface, 0)
	c.Screen.DrawTruncated(tx, r.Y+r.H-1, max(0, maxX-tx), tgt, tgtCol, pal.Surface, vt.AttrBold)
}
