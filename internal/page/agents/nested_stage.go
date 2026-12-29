package agents

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/panenav"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) nestedRailWidth(totalW int) int {
	if p.zoomed {
		return 0
	}
	return panenav.RailWidth(totalW)
}

func (p *Page) nestedRailShown() bool {
	if p.zoomed {
		return false
	}
	return p.lastW == 0 || panenav.RailWidth(p.lastW) > 0
}

func (p *Page) stageBodySize() (w, h int) {
	totalW := cmp.Or(p.lastW, 120)
	totalH := cmp.Or(p.lastH, 30)
	railW := p.nestedRailWidth(totalW)
	return max(10, totalW-railW), max(1, totalH-3)
}

func (p *Page) isSidebarFocused(s page.Snapshot) bool {
	if !nestedNavEnabled(s) {
		return p.sidebar
	}
	panes := p.workspacePanes(s)
	list := p.nestedList(s, render.DefaultPalette())
	return p.drawLive && p.effectiveNestedFocus(s, list, panes) == nestedFocusStage && p.activeStageTab() == stageTabArtifacts
}

func (p *Page) syncNestedSidebar(s page.Snapshot) {
	if p.activeStageTab() != stageTabArtifacts {
		return
	}
	panes := p.workspacePanes(s)
	list := p.nestedList(s, render.DefaultPalette())
	_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
	if !hasPane {
		return
	}
	stageW, bodyH := p.stageBodySize()
	p.sidebarPane = selected
	p.sidebarH = bodyH
	p.sidebarHost.Do(page.Settle{W: stageW, H: bodyH, Scrolloff: p.scrolloff}, s)
	p.sidebarHost.Do(page.Select{Index: p.artifact}, s)
}

func (p *Page) nestedPaneInnerRect(paneID string, w, h int, s page.Snapshot) (page.Pane, render.Rect, bool) {
	panes := p.workspacePanes(s)
	list := p.nestedList(s, render.DefaultPalette())
	_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
	if !hasPane || selected.Record.ID != paneID {
		return page.Pane{}, render.Rect{}, false
	}
	railW := p.nestedRailWidth(w)
	body := render.Rect{X: railW, Y: 3, W: w - railW, H: h - 3}
	if body.W < 4 || body.H < 2 {
		return page.Pane{}, render.Rect{}, false
	}
	return selected, body, true
}

func (p *Page) nestedInSight(s page.Snapshot) []domain.Record {
	panes := p.workspacePanes(s)
	if len(panes) == 0 {
		return nil
	}
	if p.activeStageTab() == stageTabGrid {
		layout, active, start, end := p.tiled(len(panes), s)
		if layout == "focus" && active < end {
			start, end = active, active+1
		}
		out := make([]domain.Record, 0, end-start)
		for _, pane := range panes[start:end] {
			out = append(out, pane.Record)
		}
		return out
	}
	list := p.nestedList(s, render.DefaultPalette())
	_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
	if !hasPane {
		return nil
	}
	return []domain.Record{selected.Record}
}

func settleNavScroll(list panenav.List, selectedKey string, scroll, areaH int) int {
	listH := areaH - 4
	if listH <= 0 || len(list.Items) == 0 {
		return 0
	}
	totalLines := 0
	cursorLine := -1
	var lastSec panenav.Section = -1
	for _, it := range list.Items {
		if it.Section != lastSec {
			if totalLines > 0 {
				totalLines++ // gap row
			}
			totalLines++ // section header
			lastSec = it.Section
		}
		if it.Key == selectedKey {
			cursorLine = totalLines
		}
		totalLines++
	}
	if cursorLine >= 0 {
		if cursorLine < scroll {
			scroll = cursorLine
		}
		if cursorLine >= scroll+listH {
			scroll = cursorLine - listH + 1
		}
	}
	maxScroll := max(0, totalLines-listH)
	return max(0, min(scroll, maxScroll))
}

func (p *Page) drawNested(c page.Canvas, s page.Snapshot) {
	if c.Area.W < 24 || c.Area.H < 6 {
		return
	}
	pal := c.Palette
	panes := p.workspacePanes(s)
	list := p.nestedList(s, pal)
	focus := p.effectiveNestedFocus(s, list, panes)
	tab := p.activeStageTab()
	rowIdx, paneIdx, selected, hasPane := p.resolveNestedSelection(list, panes)

	railW := p.nestedRailWidth(c.Area.W)
	stageArea := c.Area
	if railW > 0 {
		selectedKey, selectedTitle := "", ""
		if rowIdx >= 0 && rowIdx < len(list.Items) {
			selectedKey = list.Items[rowIdx].Key
			selectedTitle = list.Items[rowIdx].Title
		} else if hasPane {
			selectedTitle = paneDisplayName(selected)
		}
		now := time.Now()
		if s != nil {
			now = s.Now()
		}
		railArea := render.Rect{X: c.Area.X, Y: c.Area.Y, W: railW, H: c.Area.H}
		panenav.DrawRail(c.Screen, railArea, list, panenav.RailConfig{
			Title:         "Live Panes",
			SelectedTitle: selectedTitle,
			SelectedKey:   selectedKey,
			ActivePaneID:  selected.Record.ID,
			StablePanes:   s != nil && s.Flag("ui.by_pane_stable_panes", true),
			Focused:       focus == nestedFocusNav,
			Live:          c.Live,
			Scroll:        p.navScroll,
			Now:           now,
		}, pal)
		stageArea = render.Rect{X: c.Area.X + railW, Y: c.Area.Y, W: c.Area.W - railW, H: c.Area.H}
	}

	var arts []domain.Record
	var turns []domain.Record
	paneTitle, projTitle := "", ""
	projCol := pal.NoProject
	state := panenav.StateIdle
	liveDot := false
	liveDotTone := ""
	if hasPane {
		paneTitle = paneDisplayName(selected)
		mark := projectMarkOf(s, selected, pal)
		if mark.Assigned {
			projTitle = mark.Title
			projCol = mark.Color
		}
		if it, ok := list.PaneItem(selected.Record.ID); ok {
			state = it.State
		} else if selected.Record.StringProp("runStatus") == "running" {
			state = panenav.StateWorking
		} else if selected.Record.StringProp("runStatus") == "exited" {
			state = panenav.StateClosed
		}
		liveDot = state == panenav.StateWorking || state == panenav.StateNeedsYou
		if state == panenav.StateNeedsYou {
			liveDotTone = "orange"
		}
		arts = p.paneArtifacts(selected, s)
		turns = paneTurnsChronological(selected.Record.ID, s)
	}

	gridCount := 0
	if len(panes) > 1 {
		gridCount = len(panes)
	}
	tabs := []panenav.Tab{
		{ID: stageTabLive, Label: "Live", Dot: liveDot, DotTone: liveDotTone},
		{ID: stageTabOverview, Label: "Overview", Count: len(turns)},
		{ID: stageTabArtifacts, Label: "Artifacts", Count: len(arts)},
		{ID: stageTabGrid, Label: "Grid", Count: gridCount},
	}

	hdr := panenav.StageHeader{
		PaneTitle:     paneTitle,
		Project:       projTitle,
		ProjectColor:  projCol,
		Subtitle:      p.nestedStageSubtitle(selected, hasPane, s),
		State:         state,
		Tabs:          tabs,
		ActiveTab:     tab,
		TabBarFocused: focus == nestedFocusTabBar,
		FocusedTabIdx: p.activeStageTabIdx(),
		StageFocused:  focus == nestedFocusStage,
		Live:          c.Live,
		RightHint:     nestedStageHint(tab, hasPane, p.zoomed),
	}
	body := panenav.DrawStageHeader(c.Screen, stageArea, hdr, pal)
	if body.W < 4 || body.H < 2 {
		return
	}

	stageFocusedLive := focus == nestedFocusStage && c.Live

	switch tab {
	case stageTabLive:
		p.drawNestedLive(c, body, selected, paneIdx, hasPane, stageFocusedLive, s)
	case stageTabOverview:
		p.drawNestedOverview(c, body, selected, hasPane, stageFocusedLive, s)
	case stageTabArtifacts:
		p.drawNestedArtifacts(c, body, selected, hasPane, stageFocusedLive, s)
	case stageTabGrid:
		sub := c
		sub.Area = body
		sub.Live = stageFocusedLive
		p.paintWorkspace(declarative.Place{Canvas: sub, Snapshot: s, Rect: body})
	}
}

func (p *Page) nestedStageSubtitle(pane page.Pane, hasPane bool, s page.Snapshot) string {
	if !hasPane {
		if p.task != "" {
			return "◆ " + s.TaskTitle(p.task) + " · press enter to start a terminal or s/n to spawn an agent"
		}
		return "No open panes · press enter to start a terminal or s/n to spawn an agent"
	}
	var parts []string
	if pane.Scrolled > 0 {
		parts = append(parts, fmt.Sprintf("SCROLL -%d/%d", pane.Scrolled, max(pane.Scrolled, pane.History)))
	}
	if pane.Waiting.Count > 0 {
		parts = append(parts, fmt.Sprintf("✉ %d waiting", pane.Waiting.Count))
	}
	if sl, ok := p.pipelineSlotFor(pane.Record.ID, s); ok {
		parts = append(parts, "STAGE "+sl.StageLabel())
	}
	if p.isNoiseFree(pane.Record.ID, s) {
		parts = append(parts, "Noise-Free · N terminal")
	}
	if pane.Task != "" {
		parts = append(parts, "◆ "+s.TaskTitle(pane.Task))
	}
	if harness := strings.TrimSpace(pane.Record.StringProp("harness")); harness != "" {
		parts = append(parts, harness)
	}
	return strings.Join(parts, " · ")
}

func nestedStageHint(tab string, hasPane, zoomed bool) string {
	switch tab {
	case stageTabLive:
		if !hasPane {
			return "enter new terminal · s/n spawn"
		}
		if zoomed {
			return "enter/i attach · z unzoom · N clean"
		}
		return "enter/i attach · z zoom · N clean"
	case stageTabOverview:
		return "j/k scroll · tab next · h rail"
	case stageTabArtifacts:
		return "j/k select · enter open · D diff"
	case stageTabGrid:
		return "hjkl move · z zoom · tab live"
	default:
		return ""
	}
}

func (p *Page) drawNestedLive(c page.Canvas, body render.Rect, pane page.Pane, paneIdx int, hasPane, focusedLive bool, s page.Snapshot) {
	if !hasPane {
		sub := c
		sub.Live = focusedLive
		p.drawEmptySlotRect(sub, body, 0, true, true, page.NewActivePanes(s).Only(), s)
		return
	}
	addHit(c, body, "stage_term", pane.Record.ID, max(0, paneIdx))
	if pane.Record.StringProp("runStatus") == "exited" && paneIdx < 0 {
		p.drawNoiseFreePane(c, body, pane, max(0, paneIdx), focusedLive, s)
		return
	}
	if p.isNoiseFree(pane.Record.ID, s) {
		p.drawNoiseFree(c, body, pane, max(0, paneIdx), focusedLive, s)
		return
	}
	c.Terminal(page.Terminal{Pane: pane.Record.ID, Area: body, Focused: focusedLive})
}

func (p *Page) drawNestedArtifacts(c page.Canvas, body render.Rect, pane page.Pane, hasPane, focusedLive bool, s page.Snapshot) {
	c.Screen.FillRect(body, ' ', c.Palette.Text, c.Palette.Surface, 0)
	if !hasPane {
		c.Screen.DrawTruncated(body.X+2, body.Y+1, max(1, body.W-4), "No pane selected — select a pane in Live Panes or press enter on Live to start one.", c.Palette.Muted, c.Palette.Surface, vt.AttrItalic)
		return
	}
	p.sidebarPane = pane
	p.sidebarH = body.H
	sub := c
	sub.Area = body
	sub.Live = focusedLive
	p.sidebarHost.Draw(sub, s)
}

func (p *Page) drawNestedOverview(c page.Canvas, body render.Rect, pane page.Pane, hasPane, focusedLive bool, s page.Snapshot) {
	pal := c.Palette
	c.Screen.FillRect(body, ' ', pal.Text, pal.Bg, 0)
	if body.W < 6 || body.H < 2 {
		return
	}
	if !hasPane {
		c.Screen.DrawTruncated(body.X+2, body.Y+1, max(1, body.W-4), "No pane selected — press tab for Live or s/n to spawn a pane.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	viewH := max(1, body.H-1)
	lines := buildOverviewLines(pane, true, body.W, pal, s)
	total := len(lines)
	maxOff := max(0, total-viewH)
	off := max(0, min(p.overviewScroll, maxOff))
	end := min(total, off+viewH)

	for rowIdx := off; rowIdx < end; rowIdx++ {
		ln := lines[rowIdx]
		y := body.Y + (rowIdx - off)
		rowBG := ln.bg
		if rowBG.IsDefault() {
			rowBG = pal.Bg
		}
		if rowBG != pal.Bg {
			c.Screen.FillRect(render.Rect{X: body.X + 1, Y: y, W: max(0, body.W-2), H: 1}, ' ', pal.Text, rowBG, 0)
		}
		if ln.rule {
			drawTurnRule(c.Screen, body.X+1, y, max(0, body.W-2), ln.ruleTitle, ln.ruleMeta, pal)
			continue
		}
		x := body.X + 1
		maxX := body.X + body.W - 1
		if ln.gutter != "" && x < maxX {
			x = c.Screen.DrawText(x, y, maxX-x, ln.gutter, ln.gutterFG, rowBG, ln.gutterAttr)
		}
		if ln.prefix != "" && x < maxX {
			x = c.Screen.DrawText(x, y, maxX-x, ln.prefix, ln.prefixFG, rowBG, ln.prefixAttr)
		}
		if ln.md != nil && x < maxX {
			ln.md.Draw(c.Screen, x, y, maxX-x, rowBG, pal)
		} else if ln.text != "" && x < maxX {
			c.Screen.DrawTruncated(x, y, maxX-x, ln.text, ln.textFG, rowBG, ln.textAttr)
		}
	}

	if total > viewH {
		c.Screen.DrawScrollBadge(body.X+body.W-1, body.Y, off, end-off, total, pal, pal.Bg)
	}

	footerY := body.Y + body.H - 1
	c.Screen.FillRect(render.Rect{X: body.X, Y: footerY, W: body.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	footFG := pal.Muted
	if focusedLive {
		footFG = pal.TextDim
	}
	c.Screen.DrawTruncated(body.X+1, footerY, max(1, body.W-2), "j/k scroll · k at top → tabs · h rail · tab artifacts · i attach", footFG, pal.Surface, 0)
}

func buildOverviewLines(pane page.Pane, hasPane bool, width int, pal render.Palette, s page.Snapshot) []nfLine {
	if !hasPane {
		return nil
	}
	contentW := max(12, width-6)
	cardBG := pal.Surface
	var lines []nfLine

	lines = append(lines, nfLine{
		bg:         cardBG,
		gutter:     "┃ ",
		gutterFG:   pal.Cyan,
		gutterAttr: vt.AttrBold,
		prefix:     "PANE SUMMARY",
		prefixFG:   pal.Cyan,
		prefixAttr: vt.AttrBold,
	})

	meta := []string{paneDisplayName(pane)}
	if harness := strings.TrimSpace(pane.Record.StringProp("harness")); harness != "" {
		meta = append(meta, harness)
	}
	if st := strings.TrimSpace(pane.Record.StringProp("runStatus")); st != "" {
		meta = append(meta, st)
	}
	if mark := projectMarkOf(s, pane, pal); mark.Assigned {
		meta = append(meta, "◆ "+mark.Title)
	}
	lines = append(lines, nfLine{
		bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
		text: strings.Join(meta, " · "), textFG: pal.Text, textAttr: vt.AttrBold,
	})

	if cwd := strings.TrimSpace(pane.Record.StringProp("cwd")); cwd != "" {
		if br := strings.TrimSpace(pane.Record.StringProp("branch")); br != "" {
			cwd += "  (" + br + ")"
		}
		lines = append(lines, nfLine{
			bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
			prefix: "dir: ", prefixFG: pal.Muted, text: cwd, textFG: pal.TextDim,
		})
	}

	if pane.Task != "" {
		taskTitle := cmp.Or(s.TaskTitle(pane.Task), pane.Task)
		lines = append(lines, nfLine{
			bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
			prefix: "task: ", prefixFG: pal.Amber, prefixAttr: vt.AttrBold,
			text: "◆ " + taskTitle, textFG: pal.Text,
		})
	}

	if lane, ok := associatedPaneLane(pane.Record, s); ok {
		laneText := cmp.Or(strings.TrimSpace(lane.Title()), lane.ID)
		if st := strings.TrimSpace(lane.StringProp("laneStatus")); st != "" {
			laneText += " [" + st + "]"
		}
		lines = append(lines, nfLine{
			bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
			prefix: "lane: ", prefixFG: pal.Violet, prefixAttr: vt.AttrBold,
			text: laneText, textFG: pal.Text,
		})
		if sum := strings.TrimSpace(lane.StringProp("summary")); sum != "" {
			for _, wl := range render.Wrap(sum, contentW) {
				lines = append(lines, nfLine{
					bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
					text: wl, textFG: pal.TextDim,
				})
			}
		}
	}

	turns := paneTurnsChronological(pane.Record.ID, s)
	arts := s.Artifacts(pane.Record.ID, pane.Task)
	counts := fmt.Sprintf("%d turn(s) · %d artifact(s)", len(turns), len(arts))
	if pane.Waiting.Count > 0 {
		counts += fmt.Sprintf(" · %d waiting", pane.Waiting.Count)
	}
	lines = append(lines, nfLine{
		bg: cardBG, gutter: "┃ ", gutterFG: pal.Cyan,
		text: counts, textFG: pal.Muted,
	})
	lines = append(lines, nfLine{bg: pal.Bg})

	if len(turns) > 0 {
		lines = append(lines, nfLine{
			bg:        pal.Bg,
			rule:      true,
			ruleTitle: "RECENT EXCHANGES",
			ruleMeta:  fmt.Sprintf("%d turns", len(turns)),
		})
		lines = append(lines, buildNoiseFreeLines(pane, width, pal, s)...)
		return lines
	}

	if recent := safeRecentLines(s, pane.Record.ID, 12); len(recent) > 0 {
		lines = append(lines, nfLine{
			bg:        pal.Bg,
			rule:      true,
			ruleTitle: "RECENT TERMINAL OUTPUT",
			ruleMeta:  fmt.Sprintf("last %d lines", len(recent)),
		})
		for _, rl := range recent {
			for _, wl := range render.Wrap(rl, contentW) {
				lines = append(lines, nfLine{
					bg: pal.Bg, gutter: "│ ", gutterFG: pal.Border,
					text: wl, textFG: pal.TextDim,
				})
			}
		}
		return lines
	}

	lines = append(lines, nfLine{
		bg: pal.Bg, text: "No turns captured yet — switch to Live tab or press i to attach.",
		textFG: pal.Muted, textAttr: vt.AttrItalic,
	})
	return lines
}

func associatedPaneLane(paneRec domain.Record, s page.Snapshot) (domain.Record, bool) {
	if s == nil || paneRec.ID == "" {
		return domain.Record{}, false
	}
	laneID := strings.TrimSpace(paneRec.StringProp("laneId"))
	for lane := range s.Records("lane") {
		if lane.BoolProp("archived") {
			continue
		}
		if (laneID != "" && lane.ID == laneID) || strings.TrimSpace(lane.StringProp("paneId")) == paneRec.ID {
			return lane, true
		}
	}
	return domain.Record{}, false
}
