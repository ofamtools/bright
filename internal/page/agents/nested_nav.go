package agents

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/panenav"
	"bright/internal/render"
)

const (
	nestedFocusNav    = "nav"
	nestedFocusTabBar = "tabbar"
	nestedFocusStage  = "stage"

	stageTabLive      = "live"
	stageTabOverview  = "overview"
	stageTabArtifacts = "artifacts"
	stageTabGrid      = "grid"
)

var stageTabOrder = []string{stageTabLive, stageTabOverview, stageTabArtifacts, stageTabGrid}

func nestedNavEnabled(s page.Snapshot) bool {
	return s != nil && s.Flag(domain.NestedPaneNavSetting, true)
}

func normalizeStageTab(tab string) string {
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case stageTabOverview:
		return stageTabOverview
	case stageTabArtifacts:
		return stageTabArtifacts
	case stageTabGrid:
		return stageTabGrid
	default:
		return stageTabLive
	}
}

func (p *Page) activeStageTab() string {
	return normalizeStageTab(p.stageTab)
}

func (p *Page) activeStageTabIdx() int {
	if idx := slices.Index(stageTabOrder, p.activeStageTab()); idx >= 0 {
		return idx
	}
	return 0
}

func (p *Page) setStageTab(tab string) {
	p.stageTab = normalizeStageTab(tab)
	if p.stageTab != stageTabArtifacts {
		p.sidebar = false
	}
	if p.stageTab != stageTabGrid {
		p.sideDockFocus = false
	}
}

func (p *Page) cycleStageTab(delta int) {
	n := len(stageTabOrder)
	idx := ((p.activeStageTabIdx()+delta)%n + n) % n
	p.setStageTab(stageTabOrder[idx])
}

func (p *Page) nestedList(s page.Snapshot, pal render.Palette) panenav.List {
	return panenav.Build(s, panenav.Options{
		TaskFilter:    p.task,
		IncludeClosed: p.includeClosed,
		IncludePages:  true,
		StablePanes:   s != nil && s.Flag("ui.by_pane_stable_panes", true),
		CurrentPageID: "agents",
	}, pal)
}

func (p *Page) effectiveNestedFocus(s page.Snapshot, list panenav.List, panes []page.Pane) string {
	if !p.nestedRailShown() {
		if p.nestedFocus == nestedFocusTabBar {
			return nestedFocusTabBar
		}
		return nestedFocusStage
	}
	switch p.nestedFocus {
	case nestedFocusNav, nestedFocusTabBar, nestedFocusStage:
		return p.nestedFocus
	default:
		if list.OpenCount == 0 && len(panes) == 0 {
			return nestedFocusStage
		}
		return nestedFocusNav
	}
}

func (p *Page) resolveNestedSelection(list panenav.List, panes []page.Pane) (rowIdx int, paneIdx int, selected page.Pane, hasPane bool) {
	rowIdx = -1
	if p.navKey != "" {
		rowIdx = list.RowOfKey(p.navKey)
	}
	if rowIdx < 0 && p.navPaneID != "" {
		rowIdx = list.RowOfPane(p.navPaneID)
	}
	if rowIdx < 0 && len(panes) > 0 {
		rowIdx = list.RowOfPane(panes[clamp(p.pane, len(panes))].Record.ID)
	}
	if rowIdx < 0 {
		rowIdx = slices.IndexFunc(list.Items, func(it panenav.Item) bool { return !it.IsPage() })
	}
	if rowIdx < 0 && len(list.Items) > 0 {
		rowIdx = 0
	}

	activePaneID := ""
	if rowIdx >= 0 && rowIdx < len(list.Items) && !list.Items[rowIdx].IsPage() {
		activePaneID = list.Items[rowIdx].PaneID
	} else if p.navPaneID != "" {
		activePaneID = p.navPaneID
	} else if len(panes) > 0 {
		activePaneID = panes[clamp(p.pane, len(panes))].Record.ID
	}

	paneIdx = -1
	if activePaneID != "" {
		if i := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == activePaneID }); i >= 0 {
			return rowIdx, i, panes[i], true
		}
		if it, ok := list.PaneItem(activePaneID); ok {
			return rowIdx, -1, page.Pane{Record: it.Record, Task: it.Record.StringProp("taskId")}, true
		}
	}
	if len(panes) > 0 {
		idx := clamp(p.pane, len(panes))
		return rowIdx, idx, panes[idx], true
	}
	return rowIdx, -1, page.Pane{}, false
}

func (p *Page) syncNavToPane(paneID string, s page.Snapshot) {
	if paneID == "" {
		return
	}
	if paneID != p.navPaneID {
		p.overviewScroll = 0
		p.artifact = 0
		p.sideDockIdx = 0
	}
	p.navPaneID = paneID
	p.stay = paneID
	panes := p.workspacePanes(s)
	if i := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == paneID }); i >= 0 {
		p.pane = i
	}
	list := p.nestedList(s, render.DefaultPalette())
	if row := list.RowOfPane(paneID); row >= 0 {
		p.navKey = list.Items[row].Key
		p.navScroll = settleNavScroll(list, p.navKey, p.navScroll, p.lastH)
	}
}

func (p *Page) nestedFacts(s page.Snapshot) page.Facts {
	pal := render.DefaultPalette()
	panes := p.workspacePanes(s)
	list := p.nestedList(s, pal)
	focus := p.effectiveNestedFocus(s, list, panes)
	tab := p.activeStageTab()
	rowIdx, paneIdx, selected, hasPane := p.resolveNestedSelection(list, panes)

	f := page.Facts{
		Pane: max(0, paneIdx),
		Extra: map[string]string{
			"nestedNav":   "true",
			"nestedFocus": focus,
			"stageTab":    tab,
			"workspace":   p.task,
			"focus":       focus,
		},
	}
	if p.zoomed {
		f.Extra["zoomed"] = "true"
	}
	if hasPane {
		f.Extra["pane"] = selected.Record.ID
		f.Extra["dockScope"] = p.dockScope(s)
	}

	switch focus {
	case nestedFocusNav:
		listH := max(1, cmp.Or(p.lastH, 30)-4)
		vTop := min(max(0, p.navScroll), max(0, len(list.Items)-1))
		vBot := min(max(0, len(list.Items)-1), vTop+listH-1)
		f.Cursor = page.Cursor{
			At: max(0, rowIdx), Size: len(list.Items), Chrome: 4, RowHeight: 1, Columns: 1,
			ViewTop: vTop, ViewBottom: vBot, HasViewport: len(list.Items) > 0,
		}
		if rowIdx >= 0 && rowIdx < len(list.Items) {
			it := list.Items[rowIdx]
			if it.IsPage() {
				f.About = &page.About{
					Title: it.Title,
					Line:  "Jump to " + it.Title + " page",
					Color: "cyan",
					Keys:  [][2]string{{"enter", "Open page"}, {"h", "Main page nav"}, {"l", "Focus stage"}},
				}
			} else {
				f.Focused, f.HasFocused = it.Record, true
				f.Extra["pane"] = it.PaneID
				if i := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == it.PaneID }); i >= 0 {
					f.Pane = i
				}
			}
		} else if !hasPane {
			f.Extra["emptySlot"] = "true"
		}
		return f

	case nestedFocusTabBar:
		f.Cursor = page.Cursor{At: p.activeStageTabIdx(), Size: len(stageTabOrder), Chrome: 2, RowHeight: 1, Columns: 1}
		if hasPane {
			f.Focused, f.HasFocused = selected.Record, true
		}
		return f
	}

	switch tab {
	case stageTabLive:
		f.Extra["focus"] = "terminals"
		if !hasPane {
			f.Extra["emptySlot"] = "true"
			f.Cursor = page.Cursor{At: 0, Size: 1, Chrome: 3, RowHeight: 1, Columns: 1, HasViewport: true}
			return f
		}
		f.Focused, f.HasFocused = selected.Record, true
		f.Cursor = page.Cursor{At: max(0, paneIdx), Size: max(1, len(panes)), Chrome: 3, RowHeight: 1000, Columns: 1, HasViewport: true}
		if _, ok := p.pipelineSlotFor(selected.Record.ID, s); ok {
			f.Extra["pipelineSlot"] = "true"
		}
		if p.isNoiseFree(selected.Record.ID, s) {
			f.Extra["noiseFree"] = "true"
		}
		return f

	case stageTabOverview:
		f.Extra["focus"] = "overview"
		if hasPane {
			f.Focused, f.HasFocused = selected.Record, true
		}
		stageW, bodyH := p.stageBodySize()
		viewH := max(1, bodyH-1)
		total := len(buildOverviewLines(selected, hasPane, stageW, pal, s))
		maxScroll := max(0, total-viewH)
		at := clamp(p.overviewScroll, maxScroll+1)
		if at == 0 {
			f.Extra["overviewAtTop"] = "true"
		}
		f.Cursor = page.Cursor{
			At: at, Size: maxScroll + 1, Chrome: 4, RowHeight: 1, Columns: 1,
			ViewTop: at, ViewBottom: min(maxScroll, at+viewH-1), HasViewport: true,
		}
		return f

	case stageTabArtifacts:
		f.Extra["focus"] = "sidebar"
		var arts []domain.Record
		if hasPane {
			p.sidebarPane = selected
			arts = p.paneArtifacts(selected, s)
		}
		sf := p.sidebarHost.Facts(s)
		at := 0
		if len(arts) > 0 {
			at = clamp(p.artifact, len(arts))
			f.Focused, f.HasFocused = arts[at], true
		} else if hasPane {
			f.Focused, f.HasFocused = selected.Record, true
		}
		if len(arts) == 0 || at == 0 {
			f.Extra["artifactsAtTop"] = "true"
		}
		f.Cursor = page.Cursor{
			At: at, Size: len(arts), Chrome: 10, RowHeight: 1, Columns: 1,
			ViewTop: sf.Cursor.ViewTop, ViewBottom: sf.Cursor.ViewBottom, HasViewport: true,
		}
		return f

	case stageTabGrid:
		n := len(panes)
		layout := p.effectiveLayout(s)
		slots := p.slotCount(n, layout)
		empty := p.onEmptySlot(n, layout)
		f.Extra["focus"] = "terminals"
		f.Pane = p.pane
		f.Cursor = p.paneCursor(n, slots, layout)
		if empty {
			f.Extra["emptySlot"] = "true"
		}
		cols := max(1, f.Cursor.Columns)
		pos := clamp(p.pane, max(1, slots))
		if n > 0 && !empty {
			pane := panes[clamp(p.pane, n)]
			f.Focused, f.HasFocused = pane.Record, true
			f.Extra["pane"] = pane.Record.ID
			kids := p.sideDockPanes(pane.Record.ID, s)
			dockVisible := p.sideDockVisible(s) && len(kids) > 0
			if dockVisible {
				f.Extra["sideDock"] = "true"
			}
			if p.sideDockFocus && dockVisible {
				f.Extra["focus"] = "side_dock"
				idx := clamp(p.sideDockIdx, len(kids))
				f.Focused = kids[idx]
				f.Cursor = page.Cursor{
					At: idx, Size: len(kids), Chrome: 4, RowHeight: 1, Columns: 1,
					ViewTop: 0, ViewBottom: len(kids) - 1, HasViewport: true,
				}
				return f
			}
			if _, ok := p.pipelineSlotFor(pane.Record.ID, s); ok {
				f.Extra["pipelineSlot"] = "true"
			}
			if p.isNoiseFree(pane.Record.ID, s) {
				f.Extra["noiseFree"] = "true"
			}
		}
		if cols <= 1 || pos%cols == 0 {
			f.Extra["gridAtLeft"] = "true"
		}
		if pos < cols {
			f.Extra["gridAtTop"] = "true"
		}
		return f
	}
	return f
}

func (p *Page) nestedDo(in page.Intent, s page.Snapshot) []page.Effect {
	pal := render.DefaultPalette()
	panes := p.workspacePanes(s)
	list := p.nestedList(s, pal)
	focus := p.effectiveNestedFocus(s, list, panes)
	tab := p.activeStageTab()

	switch in := in.(type) {
	case page.Command:
		return p.nestedCommand(in, focus, tab, list, panes, s)
	case page.Select:
		return p.nestedSelect(in.Index, focus, tab, list, panes, s)
	case page.Column:
		if in.Step < 0 {
			return p.nestedLeft(focus, tab, panes, s)
		}
		if in.Step > 0 {
			return p.nestedRight(focus, tab, panes, s)
		}
	case page.Window:
		return p.nestedWindow(in, focus, tab, s)
	case page.Click:
		return p.nestedClick(in, list, panes, s)
	case page.Wheel:
		p.nestedWheel(in, focus, tab, list, panes, s)
	case page.Show:
		p.nestedShow(in.Record, s)
	case page.Settle:
		p.nestedSettle(in, s)
	}
	return nil
}

func (p *Page) nestedCommand(c page.Command, focus, tab string, list panenav.List, panes []page.Pane, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "stage_tab_next":
		p.cycleStageTab(1)
		p.syncNestedSidebar(s)
		return nil
	case "stage_tab_prev":
		p.cycleStageTab(-1)
		p.syncNestedSidebar(s)
		return nil
	case "nested_left":
		return p.nestedLeft(focus, tab, panes, s)
	case "nested_right":
		return p.nestedRight(focus, tab, panes, s)
	case "nested_up":
		if focus == nestedFocusStage {
			p.nestedFocus = nestedFocusTabBar
		}
		return nil
	case "nested_down":
		if focus == nestedFocusTabBar {
			p.nestedFocus = nestedFocusStage
			p.syncNestedSidebar(s)
		}
		return nil
	case "nested_enter":
		rowIdx, _, selected, hasPane := p.resolveNestedSelection(list, panes)
		if rowIdx >= 0 && rowIdx < len(list.Items) && list.Items[rowIdx].IsPage() {
			return []page.Effect{page.GoTo{Page: list.Items[rowIdx].PageID}}
		}
		if !hasPane {
			return []page.Effect{page.QuickTerminal{TaskID: p.task}}
		}
		p.syncNavToPane(selected.Record.ID, s)
		p.nestedFocus = nestedFocusStage
		p.syncNestedSidebar(s)
		return nil
	case "stage_attach":
		_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
		if !hasPane {
			return []page.Effect{page.QuickTerminal{TaskID: p.task}}
		}
		return []page.Effect{page.Attach{Pane: selected.Record.ID, OnAgents: false}}
	case "toggle_noise_free":
		if tab == stageTabLive {
			_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
			if !hasPane {
				return nil
			}
			if p.toggleNoiseFree(selected.Record.ID, s) {
				return []page.Effect{page.Status{Text: "Noise-Free view on (enter attach · N terminal · J/K scroll · g , settings)"}}
			}
			return []page.Effect{page.Status{Text: "Live terminal view (N noise-free)"}}
		}
		return p.command(c, s)
	case "noise_free_scroll_up", "noise_free_scroll_down":
		if tab == stageTabLive {
			_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
			if !hasPane || !p.isNoiseFree(selected.Record.ID, s) {
				return nil
			}
			step := c.N
			if step <= 0 {
				step = defaultNoiseFreeScrollStep
			}
			if c.Name == "noise_free_scroll_down" {
				step = -step
			}
			p.scrollNoiseFree(selected.Record.ID, step, s)
			return nil
		}
		return p.command(c, s)
	case "esc":
		if focus == nestedFocusStage || focus == nestedFocusTabBar {
			if p.nestedRailShown() {
				p.nestedFocus = nestedFocusNav
				return nil
			}
			return []page.Effect{page.FocusNav{}}
		}
		return []page.Effect{page.FocusNav{}}
	case "pane":
		p.pane = c.N
		p.sideDockFocus = false
		p.sideDockIdx = 0
		if len(panes) > 0 {
			p.syncNavToPane(panes[clamp(p.pane, len(panes))].Record.ID, s)
		}
		return nil
	case "terminals":
		p.sidebar = false
		p.sideDockFocus = false
		p.nestedFocus = nestedFocusStage
		if p.activeStageTab() == stageTabArtifacts {
			p.setStageTab(stageTabLive)
		}
		return nil
	case "sidebar":
		p.sidebar = true
		p.sideDockFocus = false
		p.nestedFocus = nestedFocusStage
		p.setStageTab(stageTabArtifacts)
		p.syncNestedSidebar(s)
		return nil
	case "toggle_closed_panes":
		p.includeClosed = !p.includeClosed
		return nil
	default:
		effs := p.command(c, s)
		if updated := p.workspacePanes(s); len(updated) > 0 && p.pane < len(updated) {
			p.syncNavToPane(updated[clamp(p.pane, len(updated))].Record.ID, s)
		}
		return effs
	}
}

func (p *Page) nestedLeft(focus, tab string, panes []page.Pane, s page.Snapshot) []page.Effect {
	switch focus {
	case nestedFocusNav:
		return []page.Effect{page.FocusNav{}}
	case nestedFocusTabBar:
		if idx := p.activeStageTabIdx(); idx > 0 {
			p.setStageTab(stageTabOrder[idx-1])
			p.syncNestedSidebar(s)
			return nil
		}
		if p.nestedRailShown() {
			p.nestedFocus = nestedFocusNav
			return nil
		}
		return []page.Effect{page.FocusNav{}}
	case nestedFocusStage:
		if tab == stageTabGrid && !p.sideDockFocus {
			layout := p.effectiveLayout(s)
			slots := p.slotCount(len(panes), layout)
			cols := max(1, p.paneCursor(len(panes), slots, layout).Columns)
			pos := clamp(p.pane, max(1, slots))
			if cols > 1 && pos%cols != 0 {
				p.pane = clamp(pos-1, slots)
				p.sideDockIdx = 0
				if p.pane < len(panes) {
					p.syncNavToPane(panes[p.pane].Record.ID, s)
				}
				return nil
			}
		}
		if p.nestedRailShown() {
			p.nestedFocus = nestedFocusNav
			return nil
		}
		return []page.Effect{page.FocusNav{}}
	}
	return nil
}

func (p *Page) nestedRight(focus, tab string, panes []page.Pane, s page.Snapshot) []page.Effect {
	switch focus {
	case nestedFocusNav:
		p.nestedFocus = nestedFocusStage
		p.syncNestedSidebar(s)
	case nestedFocusTabBar:
		if idx := p.activeStageTabIdx(); idx < len(stageTabOrder)-1 {
			p.setStageTab(stageTabOrder[idx+1])
			p.syncNestedSidebar(s)
		}
	case nestedFocusStage:
		if tab == stageTabGrid && !p.sideDockFocus {
			slots := p.slotCount(len(panes), p.effectiveLayout(s))
			p.pane = clamp(clamp(p.pane, slots)+1, slots)
			p.sideDockIdx = 0
			if p.pane < len(panes) {
				p.syncNavToPane(panes[p.pane].Record.ID, s)
			}
		}
	}
	return nil
}

func (p *Page) nestedWindow(in page.Window, focus, tab string, s page.Snapshot) []page.Effect {
	if in.Vertical {
		if in.Step > 0 {
			if focus == nestedFocusTabBar {
				p.nestedFocus = nestedFocusStage
				p.syncNestedSidebar(s)
				return nil
			}
			if focus == nestedFocusStage && tab == stageTabGrid {
				return p.windowVertical(in.Step, s)
			}
			return nil
		}
		if in.Step < 0 {
			if focus == nestedFocusStage && tab == stageTabGrid && p.sideDockFocus {
				return p.windowVertical(in.Step, s)
			}
			if focus == nestedFocusStage {
				p.nestedFocus = nestedFocusTabBar
			}
		}
		return nil
	}
	if in.Step < 0 {
		if focus == nestedFocusNav {
			return []page.Effect{page.FocusNav{}}
		}
		if p.nestedRailShown() {
			p.nestedFocus = nestedFocusNav
			return nil
		}
		return []page.Effect{page.FocusNav{}}
	}
	if in.Step > 0 {
		if focus == nestedFocusNav || focus == nestedFocusTabBar {
			p.nestedFocus = nestedFocusStage
			p.syncNestedSidebar(s)
			return nil
		}
		p.cycleStageTab(1)
		p.syncNestedSidebar(s)
	}
	return nil
}

func (p *Page) nestedSelect(index int, focus, tab string, list panenav.List, panes []page.Pane, s page.Snapshot) []page.Effect {
	switch focus {
	case nestedFocusNav:
		if len(list.Items) == 0 {
			return nil
		}
		idx := clamp(index, len(list.Items))
		it := list.Items[idx]
		p.navKey = it.Key
		if !it.IsPage() {
			if it.PaneID != p.navPaneID {
				p.overviewScroll = 0
				p.artifact = 0
				p.sideDockIdx = 0
			}
			p.navPaneID = it.PaneID
			p.stay = it.PaneID
			if pi := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == it.PaneID }); pi >= 0 {
				p.pane = pi
			}
		}
		p.navScroll = settleNavScroll(list, p.navKey, p.navScroll, p.lastH)
		p.syncNestedSidebar(s)
	case nestedFocusStage:
		switch tab {
		case stageTabOverview:
			p.overviewScroll = max(0, index)
		case stageTabArtifacts:
			p.artifact = max(0, index)
			p.syncNestedSidebar(s)
		case stageTabGrid:
			if p.sideDockFocus && p.sideDockVisible(s) && len(p.activeSideDockPanes(s)) > 0 {
				p.sideDockIdx = index
				return nil
			}
			p.pane = index
			p.sideDockFocus = false
			p.sideDockIdx = 0
			if len(panes) > 0 && p.pane >= 0 && p.pane < len(panes) {
				p.syncNavToPane(panes[p.pane].Record.ID, s)
			}
		}
	}
	return nil
}

func (p *Page) nestedClick(in page.Click, list panenav.List, panes []page.Pane, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "nav_back":
		return []page.Effect{page.FocusNav{}}
	case "nav_page":
		if in.ID != "" {
			return []page.Effect{page.GoTo{Page: in.ID}}
		}
		return nil
	case "nav_pane":
		idx := list.RowOfKey(in.ID)
		if idx < 0 && in.Index >= 0 && in.Index < len(list.Items) {
			idx = in.Index
		}
		if idx >= 0 && idx < len(list.Items) {
			it := list.Items[idx]
			p.navKey = it.Key
			if !it.IsPage() {
				if it.PaneID != p.navPaneID {
					p.overviewScroll = 0
					p.artifact = 0
					p.sideDockIdx = 0
				}
				p.navPaneID = it.PaneID
				p.stay = it.PaneID
				if pi := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == it.PaneID }); pi >= 0 {
					p.pane = pi
				}
			}
			p.navScroll = settleNavScroll(list, p.navKey, p.navScroll, p.lastH)
			p.nestedFocus = nestedFocusNav
			if in.Double {
				p.nestedFocus = nestedFocusStage
			}
			p.syncNestedSidebar(s)
		}
		return nil
	case "stage_tab":
		p.setStageTab(in.ID)
		p.nestedFocus = nestedFocusStage
		p.syncNestedSidebar(s)
		return nil
	case "stage_term", "term", "noise_free":
		p.nestedFocus = nestedFocusStage
		p.sideDockFocus = false
		if in.ID != "" {
			p.syncNavToPane(in.ID, s)
		}
		if in.Double && p.activeStageTab() == stageTabLive {
			_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
			if hasPane {
				return []page.Effect{page.Attach{Pane: selected.Record.ID, OnAgents: false}}
			}
		}
		return nil
	case "empty_slot":
		p.nestedFocus = nestedFocusStage
		if in.Double {
			return []page.Effect{page.QuickTerminal{TaskID: p.task}}
		}
		return p.click(in, s)
	case "artifact":
		p.nestedFocus = nestedFocusStage
		p.setStageTab(stageTabArtifacts)
		_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
		if hasPane {
			arts := p.paneArtifacts(selected, s)
			if len(arts) > 0 {
				p.artifact = clamp(in.Index, len(arts))
				p.syncNestedSidebar(s)
			}
		}
		return nil
	case "region":
		if in.ID == "sidebar" {
			p.nestedFocus = nestedFocusStage
			p.setStageTab(stageTabArtifacts)
			return nil
		}
		return p.click(in, s)
	case "pane_slot", "side_dock_pane":
		p.nestedFocus = nestedFocusStage
		effs := p.click(in, s)
		if len(panes) > 0 && p.pane >= 0 && p.pane < len(panes) {
			p.syncNavToPane(panes[p.pane].Record.ID, s)
		}
		return effs
	}
	return nil
}

func (p *Page) nestedWheel(in page.Wheel, focus, tab string, list panenav.List, panes []page.Pane, s page.Snapshot) {
	if in.Delta == 0 {
		return
	}
	if in.Kind == "nav_pane" || in.Kind == "nav_page" {
		p.navScroll = max(0, p.navScroll+in.Delta*3)
		return
	}
	if tab == stageTabOverview {
		p.overviewScroll = max(0, p.overviewScroll+in.Delta*3)
		return
	}
	if tab == stageTabArtifacts {
		_, _, selected, hasPane := p.resolveNestedSelection(list, panes)
		if hasPane {
			arts := p.paneArtifacts(selected, s)
			if len(arts) > 0 {
				p.artifact = clamp(p.artifact+in.Delta, len(arts))
				p.syncNestedSidebar(s)
			}
		}
		return
	}
	p.wheel(in, s)
}

func (p *Page) nestedShow(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "task" {
		p.task, p.pane = rec.ID, 0
		p.navKey, p.navPaneID = "", ""
		p.overviewScroll, p.artifact = 0, 0
		p.sideDockFocus, p.sideDockIdx = false, 0
		return
	}
	p.show(rec, s)
	if rec.Kind == "pane" {
		p.syncNavToPane(rec.ID, s)
		p.nestedFocus = nestedFocusStage
		if p.activeStageTab() != stageTabGrid {
			p.setStageTab(stageTabLive)
		}
	}
}

func (p *Page) nestedSettle(size page.Settle, s page.Snapshot) {
	if size.W > 0 && size.H > 0 {
		p.lastW, p.lastH = size.W, size.H
	}
	p.scrolloff = size.Scrolloff
	p.settleNoiseFreeScroll(size.W, size.H, s)
	p.goBack(s)

	pal := render.DefaultPalette()
	panes := p.workspacePanes(s)
	list := p.nestedList(s, pal)
	rowIdx, paneIdx, selected, hasPane := p.resolveNestedSelection(list, panes)
	if rowIdx >= 0 && rowIdx < len(list.Items) {
		p.navKey = list.Items[rowIdx].Key
	}
	if hasPane {
		p.navPaneID = selected.Record.ID
		if paneIdx >= 0 {
			p.pane = paneIdx
		}
	}
	p.navScroll = settleNavScroll(list, p.navKey, p.navScroll, p.lastH)

	if p.activeStageTab() == stageTabOverview {
		stageW, bodyH := p.stageBodySize()
		viewH := max(1, bodyH-1)
		total := len(buildOverviewLines(selected, hasPane, stageW, pal, s))
		maxScroll := max(0, total-viewH)
		p.overviewScroll = max(0, min(p.overviewScroll, maxScroll))
	}

	if p.activeStageTab() == stageTabGrid {
		layout := p.effectiveLayout(s)
		slots := p.slotCount(len(panes), layout)
		if slots > 0 && p.pane >= slots {
			p.pane = slots - 1
		}
		if len(panes) == 0 || p.onEmptySlot(len(panes), layout) || !p.sideDockVisible(s) {
			p.sideDockFocus = false
			p.sideDockIdx = 0
		} else {
			kids := p.sideDockPanes(panes[clamp(p.pane, len(panes))].Record.ID, s)
			if len(kids) == 0 {
				p.sideDockFocus = false
				p.sideDockIdx = 0
			} else if p.sideDockIdx >= len(kids) {
				p.sideDockIdx = len(kids) - 1
			}
		}
	} else {
		p.sideDockFocus = false
	}
	p.syncNestedSidebar(s)
}
