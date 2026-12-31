package agents

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/panestage"
	"ofam.dev/mabuchii/internal/render"
)

func nestedNavEnabled(s page.Snapshot) bool {
	return s != nil && s.Flag(domain.NestedPaneNavSetting, true)
}

func appendNestedKeys(base []page.Key) []page.Key {
	for _, r := range [][3]string{
		{"tab", "nestedNav==true", "stage_tab_next"}, {"backtab", "nestedNav==true", "stage_tab_prev"}, {"esc", "nestedNav==true", "esc"},
		{"enter", "nestedNav==true && nestedFocus==nav", "nested_enter"}, {"h left", "nestedNav==true && canLeft==true", "nested_left"},
		{"l right", "nestedNav==true && nestedFocus!=stage", "nested_right"}, {"j down enter", "nestedNav==true && nestedFocus==tabbar", "nested_down"},
		{"k up", "nestedNav==true && nestedFocus==stage && stageAtTop==true", "nested_up"},
		{"enter i", "nestedNav==true && nestedFocus==stage && stageTab==live && emptySlot!=true", "stage_attach"},
		{"enter o", "nestedNav==true && nestedFocus==stage && stageTab==artifacts", "open_artifact"},
		{"J", "nestedNav==true && nestedFocus==stage && stageTab==overview", "overview_down"}, {"K", "nestedNav==true && nestedFocus==stage && stageTab==overview", "overview_up"},
	} {
		for _, k := range strings.Fields(r[0]) {
			base = append(base, page.Key{Name: k, Mode: "normal", When: r[1], EndsCount: true, Intent: page.Command{Name: r[2]}})
		}
	}
	return base
}

// nounsListed are the panes and turns of the rail, what waits for the owner, and what names them.
var nounsListed = append([]string{"turn", "decision", "question", "message", "lane", "run", "scope", "tag", "noun"}, page.ProjectNouns...)

type recordVersions interface{ RecordsVersion(string) int64 }

func (p *Page) nestedList(s page.Snapshot, pal render.Palette) panenav.List {
	if _, ok := page.Background(s); ok {
		if list, found := p.navLists[pal]; found {
			return list
		}
		return p.navLists[render.DefaultPalette()]
	}
	opts := panenav.Options{TaskFilter: p.task, IncludeClosed: p.includeClosed, IncludePages: true, StablePanes: s != nil && s.Flag("ui.by_pane_stable_panes", true), CurrentPageID: "agents"}
	versions, ok := s.(recordVersions)
	if !ok {
		return panenav.Build(s, opts, pal)
	}
	// As on By Pane, live terminals can change independently of the saved
	// records. Include their ordering, status, names and activity in the key.
	var stamp strings.Builder
	fmt.Fprintf(&stamp, "%d %d %d %q %q %t %t %t %t %t %q %#v", page.Version(s, nounsListed...), versions.RecordsVersion("turn"), versions.RecordsVersion("pane"), p.navSettings.Stamp(s, "ui.*", "scope.active"),
		p.task, p.includeClosed, opts.StablePanes, s.Flag(panenav.SidebarUnreadPanesSetting, true),
		s.Flag("ui.scope_enabled", true), s.Flag("ui.project_filter_keep_unassigned", true), s.Search(), s.FilterMode("pane"))
	active := page.NewActivePanes(s)
	fmt.Fprintf(&stamp, " %q %t", s.FilterMode("*").ID, active.Only())
	for _, kind := range []string{"decision", "question", "scope"} {
		fmt.Fprintf(&stamp, " %d", versions.RecordsVersion(kind))
	}
	for _, wp := range s.Workspace(p.task) {
		r := wp.Record
		fmt.Fprintf(&stamp, " %q %q %q %q %q %d %d %t", r.ID, r.StringProp("runStatus"), r.Title(), r.StringProp("taskId"), r.StringProp("harness"), wp.Waiting.Count, r.UpdatedAt.UnixNano(), active.Shows(r))
		fmt.Fprintf(&stamp, " %q %t %d %t %t", r.StringProp("projectId"), r.BoolProp("unread"), r.IntProp("waitingMessages"), r.BoolProp("archived"), r.BoolProp("pendingArchive"))
	}
	if p.includeClosed {
		for r := range s.LivePanes() {
			fmt.Fprintf(&stamp, " %q %q", r.ID, r.StringProp("runStatus"))
		}
	}
	// Facts and SideNav use the default palette even when Draw uses a theme.
	if key := stamp.String(); p.navStamp != key {
		p.navStamp, p.navLists = key, make(map[render.Palette]panenav.List)
	}
	if list, found := p.navLists[pal]; found {
		return list
	}
	list := panenav.Build(s, opts, pal)
	p.navLists[pal] = list
	return list
}

func (p *Page) nestedRailShown() bool {
	return !p.zoomed && (p.lastW == 0 || panenav.RailWidth(p.lastW) > 0)
}

// nestedFocus is the part with the focus. It stays as it is while the list of pages hides the rail.
func (p *Page) nestedFocus(s page.Snapshot, list panenav.List, panes []page.Pane) string {
	f := cmp.Or(p.shell.Focus(), panestage.FocusNav)
	if page.UnifiedSideNav(s) && f == panestage.FocusNav {
		return panestage.FocusStage
	}
	if !panestage.HideRail(s) && (!p.nestedRailShown() && f != panestage.FocusTabBar || !p.shell.Initialized() && list.OpenCount == 0 && len(panes) == 0) {
		return panestage.FocusStage
	}
	return f
}

// SideNav exposes Agents' grouped live and closed panes to the shell's unified left rail.
func (p *Page) SideNav(s page.Snapshot) page.SideNav {
	if !nestedNavEnabled(s) {
		return page.SideNav{}
	}
	pal := render.DefaultPalette()
	list := p.nestedList(s, pal)
	_, _, sel, _ := p.resolveNested(list, p.workspacePanes(s))
	activeID := cmp.Or(p.shell.PaneID(), sel.Record.ID)
	stable := s != nil && s.Flag("ui.by_pane_stable_panes", true)
	order := []panenav.Section{panenav.SecNeedsYou, panenav.SecWorking, panenav.SecPanes, panenav.SecClosed}
	tones := map[panenav.Section]string{
		panenav.SecNeedsYou: "orange",
		panenav.SecWorking:  "emerald",
		panenav.SecPanes:    "cyan",
		panenav.SecClosed:   "muted",
	}
	bySec := map[panenav.Section][]page.SideNavItem{}
	for _, it := range list.Items {
		if it.IsPage() {
			continue
		}
		mark, markTone := panenav.StateTone(it.State)
		badge, badgeTone := it.Need, "orange"
		if badge == "" {
			badgeTone = "muted"
		}
		bySec[it.Section] = append(bySec[it.Section], page.SideNavItem{
			ID:        it.Key,
			Label:     it.Title,
			Icon:      mark,
			Tone:      markTone,
			BarTone:   panenav.ColorTone(it.Color, pal),
			Badge:     badge,
			BadgeTone: badgeTone,
			Active:    it.PaneID != "" && it.PaneID == activeID,
			Record:    it.Record,
		})
	}
	out := page.SideNav{Title: "Live Panes"}
	if sec, ok := panenav.UnreadSection(list, activeID, pal); ok {
		out.Sections = append(out.Sections, sec)
	}
	for _, sec := range order {
		items := bySec[sec]
		if len(items) == 0 {
			continue
		}
		name := panenav.SectionName(sec, stable)
		out.Sections = append(out.Sections, page.SideNavSection{
			ID:    strings.ToLower(strings.ReplaceAll(name, " ", "_")),
			Title: name,
			Tone:  tones[sec],
			Count: len(items),
			Items: items,
		})
	}
	return out
}

func (p *Page) resolveNested(list panenav.List, panes []page.Pane) (int, int, page.Pane, bool) {
	if p.pendingRail != nil && len(list.Items) == 0 {
		if len(panes) == 0 {
			return -1, -1, page.Pane{}, false
		}
		i := clamp(p.pane, len(panes))
		return -1, i, panes[i], true
	}
	rowIdx, pid := p.shell.Sync(list), p.shell.PaneID()
	if pid == "" && len(panes) > 0 {
		pid = panes[clamp(p.pane, len(panes))].Record.ID
		p.shell.SelectPane(pid, list)
		rowIdx = p.shell.Sync(list)
	}
	if i := slices.IndexFunc(panes, func(wp page.Pane) bool { return wp.Record.ID == pid }); i >= 0 {
		return rowIdx, i, panes[i], true
	}
	if it, ok := list.PaneItem(pid); ok {
		return rowIdx, -1, page.Pane{Record: it.Record, Task: it.Record.StringProp("taskId")}, true
	}
	if len(panes) > 0 {
		return rowIdx, clamp(p.pane, len(panes)), panes[clamp(p.pane, len(panes))], true
	}
	return rowIdx, -1, page.Pane{}, false
}

func (p *Page) syncNavToPane(paneID string, s page.Snapshot) {
	if paneID == "" {
		return
	}
	if paneID != p.shell.PaneID() {
		p.sideDockIdx = 0
	}
	p.stay = paneID
	if i := slices.IndexFunc(p.workspacePanes(s), func(wp page.Pane) bool { return wp.Record.ID == paneID }); i >= 0 {
		p.pane = i
	}
	if !p.shell.SelectPane(paneID, p.nestedList(s, render.DefaultPalette())) {
		p.shell.SetPaneID(paneID)
	}
}

func (p *Page) nestedFacts(s page.Snapshot) page.Facts {
	panes, list := p.workspacePanes(s), p.nestedList(s, render.DefaultPalette())
	focus, tab := p.nestedFocus(s, list, panes), p.shell.Tab()
	rowIdx, paneIdx, sel, hasPane := p.resolveNested(list, panes)
	if focus == panestage.FocusStage && tab == "grid" {
		p.sidebar = false
		f := p.classicFacts(s)
		f.Extra["nestedNav"], f.Extra["nestedFocus"], f.Extra["stageTab"] = "true", focus, tab
		if f.Extra["focus"] == "side_dock" { // k and j go through its rows, and from the first one back to the terminals
			return f
		}
		cols, pos := max(1, f.Cursor.Columns), clamp(p.pane, max(1, f.Cursor.Size))
		if cols <= 1 || pos%cols == 0 {
			f.Extra["gridAtLeft"], f.Extra["canLeft"] = "true", "true"
		}
		if pos < cols {
			f.Extra["gridAtTop"], f.Extra["stageAtTop"] = "true", "true"
		}
		return f
	}
	f := page.Facts{Pane: max(0, paneIdx), Extra: map[string]string{"nestedNav": "true", "nestedFocus": focus, "stageTab": tab, "workspace": p.task, "focus": focus, "canLeft": "true"}}
	if p.zoomed {
		f.Extra["zoomed"] = "true"
	}
	if hasPane {
		f.Extra["pane"], f.Extra["dockScope"], f.Focused, f.HasFocused = sel.Record.ID, p.dockScope(s), sel.Record, true
	}
	switch {
	case focus == panestage.FocusNav:
		f.Cursor = page.Cursor{At: max(0, rowIdx), Size: len(list.Items), Chrome: 4, RowHeight: 1, Columns: 1, HasViewport: len(list.Items) > 0}
		if rowIdx >= 0 && rowIdx < len(list.Items) {
			if it := list.Items[rowIdx]; it.IsPage() {
				f.Focused, f.HasFocused, f.About = domain.Record{}, false, &page.About{Title: it.Title, Line: "Jump to " + it.Title + " page", Color: "cyan"}
			} else {
				f.Focused, f.HasFocused, f.Extra["pane"] = it.Record, true, it.PaneID
			}
		} else if !hasPane {
			f.Extra["emptySlot"] = "true"
		}
	case focus == panestage.FocusTabBar:
		f.Cursor = page.Cursor{At: p.shell.TabIndex(), Size: 4, Chrome: 2, RowHeight: 1, Columns: 1}
	case tab == "live":
		f.Extra["focus"], f.Extra["stageAtTop"] = "terminals", "true"
		if !hasPane {
			f.Extra["emptySlot"], f.Cursor = "true", page.Cursor{Size: 1, Chrome: 3, RowHeight: 1, Columns: 1, HasViewport: true}
			return f
		}
		f.Cursor = page.Cursor{At: max(0, paneIdx), Size: max(1, len(panes)), Chrome: 3, RowHeight: 1000, Columns: 1, HasViewport: true}
		if _, ok := p.pipelineSlotFor(sel.Record.ID, s); ok {
			f.Extra["pipelineSlot"] = "true"
		}
		if p.isNoiseFree(sel.Record.ID, s) {
			f.Extra["noiseFree"] = "true"
		}
	case tab == "overview":
		at := p.shell.OverScroll()
		f.Extra["focus"], f.Cursor = "overview", page.Cursor{At: at, Size: at + 100, Chrome: 4, RowHeight: 1, Columns: 1, HasViewport: true}
		if at == 0 {
			f.Extra["overviewAtTop"], f.Extra["stageAtTop"] = "true", "true"
		}
	case tab == "artifacts":
		arts, at := panestage.Artifacts(s, sel.Record, sel.Task), 0
		if len(arts) > 0 {
			at = clamp(p.shell.ArtIdx(), len(arts))
			f.Focused, f.HasFocused = arts[at], true
		}
		f.Extra["focus"], f.Cursor = "sidebar", page.Cursor{At: at, Size: len(arts), Chrome: 4, RowHeight: 1, Columns: 1, HasViewport: true}
		if len(arts) == 0 || at == 0 {
			f.Extra["artifactsAtTop"], f.Extra["stageAtTop"] = "true", "true"
		}
	}
	return f
}

func (p *Page) nestedDo(in page.Intent, s page.Snapshot) []page.Effect {
	panes, list := p.workspacePanes(s), p.nestedList(s, render.DefaultPalette())
	focus, tab := p.nestedFocus(s, list, panes), p.shell.Tab()
	rowIdx, _, sel, hasPane := p.resolveNested(list, panes)
	setFocus := func(f string) { p.shell.SetFocus(f); p.shell.MarkInitialized() }
	leave := func() []page.Effect {
		if p.nestedRailShown() && !panestage.HideRail(s) {
			setFocus(panestage.FocusNav)
			return nil
		}
		return []page.Effect{page.FocusNav{}}
	}
	openArt := func() []page.Effect {
		if arts := panestage.Artifacts(s, sel.Record, sel.Task); len(arts) > 0 {
			if rec := arts[clamp(p.shell.ArtIdx(), len(arts))]; rec.Kind == "question" || rec.Kind == "decision" {
				return []page.Effect{page.Follow{Record: rec}}
			} else {
				return []page.Effect{page.Open{Ref: rec.Ref()}}
			}
		}
		return nil
	}
	syncFromPane := func() {
		if up := p.workspacePanes(s); p.pane >= 0 && p.pane < len(up) {
			p.syncNavToPane(up[p.pane].Record.ID, s)
		}
	}
	stepCol := func(delta int) []page.Effect {
		switch {
		case focus == panestage.FocusNav && delta < 0:
			return []page.Effect{page.FocusNav{}}
		case focus == panestage.FocusNav:
			if rowIdx >= 0 && rowIdx < len(list.Items) && list.Items[rowIdx].IsPage() {
				return []page.Effect{page.GoTo{Page: list.Items[rowIdx].PageID}}
			}
			setFocus(panestage.FocusStage)
		case focus == panestage.FocusTabBar:
			if p.shell.StepTabBar(delta) {
				return leave()
			}
		case tab == "grid" && !p.sideDockFocus:
			slots := p.slotCount(len(panes), p.effectiveLayout(s))
			cols, pos := max(1, p.paneCursor(len(panes), slots, p.effectiveLayout(s)).Columns), clamp(p.pane, max(1, slots))
			if delta < 0 && (cols <= 1 || pos%cols == 0) {
				return leave()
			}
			p.classicDo(page.Column{Step: delta}, s)
			syncFromPane()
		case delta < 0:
			return leave()
		}
		return nil
	}
	switch in := in.(type) {
	case page.Command:
		switch in.Name {
		case "nested_nav_focus":
			p.zoomed, p.sidebar, p.sideDockFocus = false, false, false
			setFocus(panestage.FocusNav)
		case "enter_stage":
			p.sidebar, p.sideDockFocus = false, false
			setFocus(panestage.FocusStage)
		case "stage_tab_next", "stage_tab_prev":
			p.shell.StepTab(map[bool]int{true: 1, false: -1}[in.Name == "stage_tab_next"])
		case "nested_left", "nested_right":
			return stepCol(map[bool]int{true: -1, false: 1}[in.Name == "nested_left"])
		case "nested_up", "nested_down":
			if in.Name == "nested_up" && focus == panestage.FocusStage {
				setFocus(panestage.FocusTabBar)
			} else if in.Name == "nested_down" && focus == panestage.FocusTabBar {
				setFocus(panestage.FocusStage)
			}
		case "nested_enter", "stage_attach":
			if in.Name == "nested_enter" && rowIdx >= 0 && rowIdx < len(list.Items) {
				it := list.Items[rowIdx]
				if it.IsPage() {
					return []page.Effect{page.GoTo{Page: it.PageID}}
				}
				if it.Section == panenav.SecNeedsYou {
					if effs := panenav.NeedJumpEffects(s, it); len(effs) > 0 {
						p.syncNavToPane(it.PaneID, s)
						if it.Record.StringProp("runStatus") == "needs_input" {
							p.shell.SetTab("live")
						}
						return effs
					}
				}
			}
			if !hasPane {
				return []page.Effect{page.QuickTerminal{TaskID: p.task}}
			}
			if in.Name == "stage_attach" || tab == "live" {
				p.syncNavToPane(sel.Record.ID, s)
				return []page.Effect{page.Attach{Pane: sel.Record.ID, OnAgents: false}}
			}
			p.syncNavToPane(sel.Record.ID, s)
			setFocus(panestage.FocusStage)
		case "open_artifact":
			return openArt()
		case "overview_down", "overview_up":
			p.shell.ScrollOver(map[bool]int{true: 3, false: -3}[in.Name == "overview_down"])
		case "esc":
			if focus != panestage.FocusNav {
				return leave()
			}
			return []page.Effect{page.FocusNav{}}
		case "terminals", "sidebar":
			p.sidebar, p.sideDockFocus = false, false
			setFocus(panestage.FocusStage)
			p.shell.SetTab(map[bool]string{true: "artifacts", false: "live"}[in.Name == "sidebar"])
		case "toggle_closed_panes":
			p.includeClosed = !p.includeClosed
		default:
			effs := p.command(in, s)
			syncFromPane()
			return effs
		}
	case page.SideNavSelect:
		idx := list.RowOfKey(in.ID)
		if idx < 0 {
			idx = list.RowOfPane(in.ID)
		}
		if idx >= 0 {
			if it, ok := p.shell.SelectIndex(idx, list); ok && !it.IsPage() {
				p.syncNavToPane(it.PaneID, s)
			}
		}
		if !in.Preview {
			setFocus(panestage.FocusStage)
		}
		return nil
	case page.Select:
		switch {
		case focus == panestage.FocusNav:
			if it, ok := p.shell.SelectIndex(in.Index, list); ok && !it.IsPage() {
				p.syncNavToPane(it.PaneID, s)
			}
		case tab == "overview":
			p.shell.ScrollOver(in.Index - p.shell.OverScroll())
		case tab == "artifacts":
			p.shell.SetArtIdx(in.Index)
		case tab == "grid":
			p.classicDo(in, s)
			syncFromPane()
		}
	case page.Column:
		return stepCol(in.Step)
	case page.Window:
		switch {
		case in.Vertical && in.Step > 0 && focus == panestage.FocusTabBar:
			setFocus(panestage.FocusStage)
		case in.Vertical && in.Step < 0 && focus == panestage.FocusStage && !(tab == "grid" && p.sideDockFocus):
			setFocus(panestage.FocusTabBar)
		case in.Vertical && focus == panestage.FocusStage && tab == "grid":
			return p.windowVertical(in.Step, s)
		case !in.Vertical && in.Step < 0:
			if focus == panestage.FocusNav {
				return []page.Effect{page.FocusNav{}}
			}
			return leave()
		case !in.Vertical && in.Step > 0 && focus != panestage.FocusStage:
			setFocus(panestage.FocusStage)
		case !in.Vertical && in.Step > 0:
			p.shell.StepTab(1)
		}
	case page.Click:
		if effs, handled, _ := p.shell.HandleClick(in, list); handled {
			if in.Kind == "nav_pane" || in.Kind == "stage_tab" {
				p.shell.MarkInitialized()
				p.syncNavToPane(p.shell.PaneID(), s)
			}
			return effs
		}
		setFocus(panestage.FocusStage)
		switch in.Kind {
		case "stage_term", "term", "noise_free":
			p.sideDockFocus = false
			p.syncNavToPane(in.ID, s)
			if in.Double && tab == "live" && hasPane {
				return []page.Effect{page.Attach{Pane: sel.Record.ID, OnAgents: false}}
			}
		case "empty_slot":
			if in.Double {
				return []page.Effect{page.QuickTerminal{TaskID: p.task}}
			}
			return p.click(in, s)
		case "artifact":
			p.shell.SetTab("artifacts")
			p.shell.SetArtIdx(in.Index)
			if in.Double {
				return openArt()
			}
		case "pane_slot", "side_dock_pane", "region":
			if in.Kind == "region" && in.ID == "sidebar" {
				p.shell.SetTab("artifacts")
				return nil
			}
			effs := p.click(in, s)
			syncFromPane()
			return effs
		}
	case page.Wheel:
		if in.Delta != 0 && tab == "overview" {
			p.shell.ScrollOver(in.Delta * 3)
		} else if in.Delta != 0 && tab == "artifacts" {
			p.shell.SetArtIdx(p.shell.ArtIdx() + in.Delta)
		} else if in.Delta != 0 {
			p.wheel(in, s)
		}
	case page.Show:
		if in.Record.Kind == "task" {
			p.task, p.pane, p.sideDockFocus, p.sideDockIdx = in.Record.ID, 0, false, 0
			p.shell.SetNavKey("")
			p.shell.SetPaneID("")
			p.shell.ResetOverScroll()
			p.shell.SetArtIdx(0)
			return nil
		}
		p.show(in.Record, s)
		if in.Record.Kind == "pane" {
			p.syncNavToPane(in.Record.ID, s)
			setFocus(panestage.FocusStage)
			if tab != "grid" {
				p.shell.SetTab("live")
			}
		}
	case page.Settle:
		p.settle(in, s)
		if _, paneIdx, _, _ := p.resolveNested(list, panes); paneIdx >= 0 {
			p.pane = paneIdx
		}
		if tab != "grid" {
			p.sideDockFocus = false
		}
	}
	return nil
}

func (p *Page) drawNested(c page.Canvas, s page.Snapshot) {
	if c.Area.W < 24 || c.Area.H < 6 {
		return
	}
	hideRail := panestage.HideRail(s)
	// Without the unified rail, a hidden rail means that the focus is in the list of pages, so
	// nothing here shows it. The unified rail always hides it, and the shell says who has the focus.
	c.Live = c.Live && (!hideRail || page.UnifiedSideNav(s))
	pal, panes := c.Palette, p.workspacePanes(s)
	list := p.nestedList(s, pal)
	p.shell.SetFocus(p.nestedFocus(s, list, panes))
	_, paneIdx, sel, hasPane := p.resolveNested(list, panes)
	var arts []domain.Record
	hdr, turns := panenav.StageHeader{ProjectColor: pal.NoProject, State: panenav.StateIdle}, 0
	if c.Area.W >= 110 {
		hdr.RightHint = "tab · h rail · z zoom"
	}
	if hasPane {
		hdr.PaneTitle = paneDisplayName(sel)
		if mark := projectMarkOf(s, sel, pal); mark.Assigned {
			hdr.Project, hdr.ProjectColor = mark.Title, mark.Color
		}
		if it, ok := list.PaneItem(sel.Record.ID); ok {
			hdr.State = it.State
		}
		arts, turns = panestage.Artifacts(s, sel.Record, sel.Task), len(p.paneTurnsChronological(sel.Record.ID, s))
		parts := []string{sel.Record.StringProp("harness")}
		if sel.Task != "" {
			parts = append(parts, "◆ "+s.TaskTitle(sel.Task))
		}
		if sel.Scrolled > 0 {
			parts = append(parts, fmt.Sprintf("SCROLL -%d/%d", sel.Scrolled, max(sel.Scrolled, sel.History)))
		}
		if sel.Waiting.Count > 0 {
			parts = append(parts, fmt.Sprintf("✉ %d waiting", sel.Waiting.Count))
		}
		hdr.Subtitle = strings.Trim(strings.Join(parts, " · "), " ·")
	}
	hdr.Tabs = []panenav.Tab{
		{ID: "live", Label: "Live", Dot: hdr.State == panenav.StateWorking || hdr.State == panenav.StateNeedsYou},
		{ID: "overview", Label: "Overview", Count: turns}, {ID: "artifacts", Label: "Artifacts", Count: len(arts)},
		{ID: "grid", Label: "Grid", Count: map[bool]int{true: len(panes)}[len(panes) > 1]},
	}
	body, _ := p.shell.DrawChrome(c, s, list, "Live Panes", s != nil && s.Flag("ui.by_pane_stable_panes", true), hdr, p.zoomed || hideRail)
	if body.W < 4 || body.H < 2 {
		return
	}
	stageFocused := p.shell.Focus() == panestage.FocusStage && c.Live
	switch p.shell.Tab() {
	case "live":
		if !hasPane {
			sub := c
			sub.Live = stageFocused && c.Live
			p.drawEmptySlotRect(sub, body, 0, true, true, page.NewActivePanes(s).Only(), s)
		} else if paneIdx < 0 || p.isNoiseFree(sel.Record.ID, s) {
			p.drawNoiseFree(c, body, sel, max(0, paneIdx), stageFocused && c.Live, s)
		} else if c.Terminal != nil {
			termArea := body
			if sel.Waiting.Count > 0 && termArea.H > 3 {
				termArea.H--
				drawWaiting(c, render.Rect{X: body.X, Y: body.Y - 1, W: body.W, H: body.H + 1}, sel.Waiting, s)
			}
			hdrRect := render.Rect{X: body.X + body.W/2, Y: body.Y - 1, W: max(0, body.W-body.W/2-1), H: 1}
			c.Terminal(page.Terminal{Pane: sel.Record.ID, Area: termArea, Header: hdrRect, Focused: stageFocused && c.Live})
		}
	case "overview":
		p.shell.DrawOverview(c, s, sel.Record, sel.Task, body, stageFocused)
	case "artifacts":
		p.shell.DrawArtifacts(c, s, arts, body, stageFocused)
	case "grid":
		sub := c
		sub.Area, sub.Live = body, stageFocused && c.Live
		p.paintWorkspace(declarative.Place{Canvas: sub, Snapshot: s, Rect: body})
	}
}

func (p *Page) nestedPaneInnerRect(paneID string, w, h int, s page.Snapshot) (page.Pane, render.Rect, bool) {
	_, _, sel, hasPane := p.resolveNested(p.nestedList(s, render.DefaultPalette()), p.workspacePanes(s))
	if !hasPane || sel.Record.ID != paneID {
		return page.Pane{}, render.Rect{}, false
	}
	_, stage, _ := panestage.Split(render.Rect{W: w, H: h}, p.zoomed || panestage.HideRail(s))
	body := render.Rect{X: stage.X, Y: stage.Y + 3, W: stage.W, H: stage.H - 3}
	return sel, body, body.W >= 4 && body.H >= 2
}
