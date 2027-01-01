package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/app/visualpick"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/pickerhub"
)

// Universal pickers corresponding to every cycling action in mabuchii:
//   - pane.pick_layout  (g l) <-> pane.cycle_layout (g L)
//   - ui.theme.pick     (g T) <-> ui.theme.cycle    (g t)
//   - task.pick_status  (S)   <-> task.cycle_status (s)
//   - task.pick_priority(P)
//   - ui.page.pick      (g j) <-> ui.page.prev/next ([ / ]) + Config tabs + Data nouns
//   - pane.pick         (g a) <-> Agents tab pane cycling
//   - pomodoro.pick     (g P) <-> pomodoro.toggle   (g p)
//   - pipeline.pick     (g k) <-> Pipelines h/l cycling

func (a *App) openLayoutPicker() {
	layouts := []struct {
		id, label, desc string
	}{
		{"grid", "Grid", "Simultaneous 2x2 tiled multi-agent grid"},
		{"columns", "Columns", "Side-by-side equal vertical columns"},
		{"stack", "Stack", "Primary master pane + vertical side stack"},
		{"focus", "Focus", "Single active pane filling the full workspace"},
	}
	items := make([]picker.Item, 0, len(layouts))
	for _, l := range layouts {
		badge := "layout"
		col := "cyan"
		if a.ui.paneLayout() == l.id {
			badge = "active"
			col = "emerald"
		}
		items = append(items, picker.Item{
			ID:     l.id,
			Label:  l.label,
			Badge:  badge,
			Detail: l.desc,
			Color:  col,
		})
	}
	layoutHint := "Select layout directly"
	if k := a.actionKey("pane.cycle_layout", defaultCycleLayoutKey); k != "" {
		layoutHint += " (" + k + " cycles)"
	}
	a.openPicker("Pick Multiplexer Layout", layoutHint, items, func(it picker.Item) {
		a.ui.setMuxLayout(it.ID)
		a.tell(pageAgents, agents.Unzoom())
		a.runAction("record.set", map[string]any{"kind": "setting", "id": "mux.layout", "key": "value", "value": it.ID})
		a.ui.setStatus("Mux layout -> "+it.ID, false)
	})
}

func (a *App) openThemePicker() {
	cur, themes := a.ui.settingString("ui.theme", "obsidian"), a.ui.listOf("theme")
	if a.ui.settingBool(visualpick.Setting, true) {
		a.openDialog(overlayPicker, visualpick.ThemeSpec(themes, cur, false, a.startsInFilter("picker.theme", false, len(themes))), func(res any) {
			if val, ok := visualpick.Picked(res); ok {
				a.runAction("ui.theme.pick", map[string]any{"theme": val})
			}
		})
		return
	}
	a.openPicker("Pick Color Theme", "Choose theme directly (g t cycles)", visualpick.FallbackThemeItems(themes, cur), func(it picker.Item) {
		a.runAction("ui.theme.pick", map[string]any{"theme": it.ID})
	})
}

func (a *App) openTaskStatusPicker(rec domain.Record) {
	cur := rec.StringProp("status")
	var listRec domain.Record
	if cid := domain.TaskChecklistID(rec); cid != "" {
		if got, err := a.stored(context.Background(), domain.Ref{Kind: "checklist", ID: cid}); err == nil {
			listRec = got
		}
	}
	states := domain.ChecklistStates(listRec, true)
	descs := map[string]struct{ label, desc string }{
		"todo":        {"Todo", "Queued / not started yet"},
		"in_progress": {"In Progress", "Actively being worked on"},
		"review":      {"Review", "Ready for verification or review"},
		"blocked":     {"Blocked", "Waiting on dependency or owner input"},
		"done":        {"Done", "Completed (cascades to subtasks if enabled)"},
	}
	items := make([]picker.Item, 0, len(states))
	for _, st := range states {
		label, desc := st.Name, "List state"
		if st.Terminal {
			desc = "Completed state (cascades to subtasks if enabled)"
		}
		if d, ok := descs[st.Name]; ok {
			label, desc = d.label, d.desc
		}
		badge := st.Name
		if st.Name == cur {
			badge = "current"
		}
		items = append(items, picker.Item{
			ID:     st.Name,
			Label:  label,
			Badge:  badge,
			Detail: desc,
			Color:  st.Color,
		})
	}
	noticeMsg, noticeTone := a.emptyNotice(rec)
	a.openPickerWith(picker.Ask{Title: "Set Status · " + rec.Title(), Hint: "Pick exact status directly (s cycles)", Notice: noticeMsg, NoticeTone: noticeTone, Items: items, Insert: true}, false, false, func(it picker.Item) {
		a.runAction("task.pick_status", map[string]any{"id": rec.ID, "status": it.ID})
	})
}

func (a *App) openChecklistItemStatePicker(rec domain.Record) {
	cur := strings.TrimSpace(rec.StringProp("state"))
	var listRec domain.Record
	if cid := strings.TrimSpace(rec.StringProp("checklistId")); cid != "" {
		if got, err := a.stored(context.Background(), domain.Ref{Kind: "checklist", ID: cid}); err == nil {
			listRec = got
		}
	}
	states := domain.ParseListStates([]string{"open", "done"})
	if listRec.Props != nil && listRec.Props["states"] != nil {
		states = domain.ParseListStates(listRec.Props["states"])
	}
	if cur == "" && len(states) > 0 {
		cur = states[0].Name
	}
	items := make([]picker.Item, 0, len(states))
	for _, st := range states {
		badge := st.Name
		if strings.EqualFold(st.Name, cur) {
			badge = "current"
		}
		desc := "Checklist state"
		if st.Terminal {
			desc = "Completed state"
		}
		items = append(items, picker.Item{
			ID:     st.Name,
			Label:  st.Name,
			Badge:  badge,
			Detail: desc,
			Color:  st.Color,
		})
	}
	noticeMsg, noticeTone := a.emptyNotice(rec)
	a.openPickerWith(picker.Ask{Title: "Set State · " + rec.Title(), Hint: "Choose a checklist state", Notice: noticeMsg, NoticeTone: noticeTone, Items: items, Insert: true}, false, false, func(it picker.Item) {
		a.runAction("checklist_item.pick_state", map[string]any{"id": rec.ID, "state": it.ID})
	})
}

func (a *App) openTaskPriorityPicker(rec domain.Record) {
	cur := rec.StringProp("priority")
	prios := []struct {
		id, label, desc, color string
	}{
		{"p0", "P0 · Critical", "Drop everything / highest urgency", "rose"},
		{"p1", "P1 · High", "Important next work", "amber"},
		{"p2", "P2 · Normal", "Standard backlog priority", "cyan"},
		{"p3", "P3 · Low", "Nice to have / someday", "muted"},
	}
	items := make([]picker.Item, 0, len(prios))
	for _, p := range prios {
		badge := p.id
		if p.id == cur {
			badge = "current"
		}
		items = append(items, picker.Item{
			ID:     p.id,
			Label:  p.label,
			Badge:  badge,
			Detail: p.desc,
			Color:  p.color,
		})
	}
	noticeMsg, noticeTone := a.emptyNotice(rec)
	a.openPickerWith(picker.Ask{Title: "Set Priority · " + rec.Title(), Hint: "Pick task priority directly", Notice: noticeMsg, NoticeTone: noticeTone, Items: items, Insert: true}, false, false, func(it picker.Item) {
		a.runAction("task.pick_priority", map[string]any{"id": rec.ID, "priority": it.ID})
	})
}

func (a *App) openPageJumpPicker() {
	var items []picker.Item
	seen := map[pageID]bool{}
	std := a.ui.standardMainPages()
	pages := make([]mainPage, 0, len(std))
	for _, row := range a.pageRows() { // in the order of the list, then the hidden ones
		for _, p := range std {
			if row.Kind == "builtin" && string(p.id) == row.ID {
				seen[p.id] = true
				pages = append(pages, p)
			}
		}
	}
	for _, p := range std {
		if !seen[p.id] {
			pages = append(pages, p)
		}
	}
	for _, p := range pages {
		way := a.wayToPage(p.id)
		badge := "[" + strings.TrimPrefix(way, "g ") + "]"
		if strings.HasPrefix(way, "g j ") {
			badge = "[·]"
		}
		col := "cyan"
		if a.ui.onPage(p.id) {
			badge = "active"
			col = "emerald"
		}
		items = append(items, picker.Item{
			ID:     "page:" + string(p.id),
			Label:  a.ui.mainLabel(p.id, p.label),
			Badge:  badge,
			Detail: "Workspace page (" + way + ")",
			Color:  col,
		})
	}
	items = append(items, a.search.workPickerItems()...)
	items = append(items, picker.Item{
		ID: "page:" + string(pageMyQuestions), Label: "? My questions (What You Asked)", Badge: a.pageKeyBadge(pageMyQuestions),
		Detail: "Your questions in your own words, with the answers", Color: "cyan",
	})
	if a.ui.pullsInNavigation() {
		items = append(items, picker.Item{
			ID: "page:" + string(pagePulls), Label: "⑂ Pull requests (Yours and To Review)", Badge: a.pageKeyBadge(pagePulls),
			Detail: "Your pull requests: what needs you first", Color: "pink",
		})
	}
	if a.ui.noiseInNavigation() {
		items = append(items, picker.Item{
			ID: "page:" + string(pageNoise), Label: "◉ " + a.ui.noiseTitle() + " (What Others Want From You)", Badge: a.pageKeyBadge(pageNoise),
			Detail: "Noise, urusai, うるさい: reviews that others ask of you, what needs you first, and every read that Mabuchii made", Color: "orange",
		})
	}
	if a.ui.byPaneInNavigation() && !a.ui.byPaneStandardPage() && !a.ui.panesReplacesAgents() {
		items = append(items, picker.Item{
			ID:     "page:" + string(pageByPane),
			Label:  "◫ Panes (What Each Pane Does and Asks)",
			Badge:  "page",
			Detail: "Each pane: what it works on, the conversation with it, and badges for what waits there",
			Color:  "cyan",
		})
	}
	if a.ui.nounsInNavigation() {
		items = append(items, picker.Item{
			ID:     "page:" + string(pageNouns),
			Label:  "◈ Nouns (Look, Keys & Missing Actions)",
			Badge:  "page",
			Detail: "Nouns on the left; look, where enter goes, pages, actions, keys and missing actions on the right",
			Color:  "cyan",
		})
	}
	for _, p := range domain.MorePages() {
		// The directory remains reachable here when removed from the rail.
		if pageID(p.ID) == pagePages {
			items = append(items, picker.Item{ID: "page:" + p.ID, Label: p.Icon + " " + p.Title, Badge: "page", Detail: p.Hint, Color: p.Color})
		}
	}
	items = append(items, a.ui.tagsPickerItems()...)
	items = append(items, a.branchesPickerItems()...)
	items = append(items, a.ui.dashboardPickerItems()...)
	items = append(items, a.ui.undoTreePickerItems()...)
	items = append(items, a.ui.topicsPickerItems()...)
	items = append(items, a.ui.agentTasksPickerItems()...)
	items = append(items, a.ui.helpersPickerItems()...)
	if a.ui.lanesOwnPage() {
		items = append(items, picker.Item{
			ID: "page:" + string(pageLanes), Label: "═ Lanes (Workstreams & Progress Bars)", Badge: "page",
			Detail: "Active workstream lane trees, segmented status progress bars, linked panes, and dossiers", Color: "emerald",
		})
	}
	items = append(items, a.releasesPickerItems()...)
	items = append(items, a.ui.resultPickerItems()...)
	items = append(items, a.ui.systemPickerItems()...)
	items = append(items, a.ui.writesPickerItems()...)
	items = append(items, a.ui.usagePickerItems()...)
	items = append(items, a.ui.audioPickerItems()...)
	items = append(items,
		picker.Item{
			ID:     "page:" + string(pageReplay),
			Label:  "▶ Replay (Player & Checklist Editor)",
			Badge:  a.pageKeyBadge(pageReplay),
			Detail: "Dot-stepper prompt player, checklist editor, auto-play & output capture",
			Color:  "emerald",
		},
		picker.Item{
			ID:     "page:" + string(pageActivity),
			Label:  "≡ Activity (Background History)",
			Badge:  a.pageKeyBadge(pageActivity),
			Detail: "Reverse-chronological timeline of summaries, runs, turns & signals",
			Color:  "cyan",
		},
		picker.Item{
			ID:     "page:" + string(pagePrompts),
			Label:  "✦ Prompts (Saved Prompts & Summarize)",
			Badge:  a.pageKeyBadge(pagePrompts),
			Detail: "Nested-nav saved prompts & summarization templates by kind/project",
			Color:  "violet",
		},
		picker.Item{
			ID:     "page:" + string(pageChecklists),
			Label:  "☑ Checklists (Custom Lists & Per-List States)",
			Badge:  a.pageKeyBadge(pageChecklists),
			Detail: "Multiple named/unnamed checklists with custom per-list states & outliner editing",
			Color:  "emerald",
		},
		picker.Item{
			ID:     "page:" + string(pageFiles),
			Label:  "▤ Files (Picker Prototypes)",
			Badge:  a.pageKeyBadge(pageFiles),
			Detail: "5 switchable file picker prototypes (tab/v/1-5)",
			Color:  "cyan",
		},
		picker.Item{
			ID:     "page:" + string(pageSandbox),
			Label:  "⌨ Key Boxes (Binding Sandbox & Keymap Auditor)",
			Badge:  cmp.Or(a.normalKeyOf("ui.sandbox.open"), "page"),
			Detail: "Interactive Key Boxes card grid, prefix budgets, open gaps, and live keypress capture",
			Color:  "cyan",
		},
		picker.Item{
			ID:     "__pin_editor__",
			Label:  "📌 Page Pins & Tailored Editors…",
			Badge:  "g e",
			Detail: "Pin pages permanently to the top bar or edit nouns directly",
			Color:  "amber",
		},
	)
	for _, cp := range a.lib.customPagesList() {
		badge := cmp.Or(cp.StringProp("pageKind"), "page")
		if cp.BoolProp("pinned") {
			badge = "📌 " + badge
		}
		items = append(items, picker.Item{
			ID:     "custom_page:" + cp.ID,
			Label:  "▤ " + cp.Title(),
			Badge:  badge,
			Detail: cmp.Or(cp.StringProp("summary"), "Custom page ("+cp.ID+")"),
			Color:  "violet",
		})
	}
	cfgTabs := []string{"Modes", "Bindings", "Themes", "Settings", "Profiles", "Schedules", "Pomodoros", "Filter Modes", "Programs"}
	for i, name := range cfgTabs {
		items = append(items, picker.Item{
			ID:     fmt.Sprintf("cfg:%d", i),
			Label:  "Config · " + name,
			Badge:  "config",
			Detail: "Jump directly to Config > " + name,
			Color:  "blue",
		})
	}
	for i, sc := range a.ui.cachedSchemas() {
		cnt := a.ui.countOf(sc.Kind)
		items = append(items, picker.Item{
			ID:     fmt.Sprintf("data:%d", i),
			Label:  fmt.Sprintf("Data · %s %s", sc.Icon, sc.Kind),
			Badge:  fmt.Sprintf("%d", cnt),
			Detail: sc.Plural,
			Color:  sc.Color,
		})
	}
	a.openPicker("Jump to Page, Config Tab, or Data Noun", "Fuzzy jump anywhere ([ / ] cycles pages)", items, func(it picker.Item) {
		switch {
		case it.ID == "__pin_editor__":
			a.openPagePinsEditor()
		case strings.HasPrefix(it.ID, "custom_page:"):
			a.openCustomPage(strings.TrimPrefix(it.ID, "custom_page:"))
		case strings.HasPrefix(it.ID, "page:"):
			target := pageID(strings.TrimPrefix(it.ID, "page:"))
			a.switchPage(target)
			a.ui.setStatus("Page -> "+pageName(target), false)
			if target == pageResult {
				a.openKept()
			}
		case strings.HasPrefix(it.ID, "cfg:"):
			var idx int
			_, _ = fmt.Sscanf(it.ID, "cfg:%d", &idx)
			a.openHostedPage(pageConfig, config.Tab(idx))
			a.ui.setStatus("Config -> "+it.Label, false)
		case strings.HasPrefix(it.ID, "data:"):
			var idx int
			_, _ = fmt.Sscanf(it.ID, "data:%d", &idx)
			a.openHostedPage(pageData, data.Noun(idx))
			a.ui.setStatus("Data -> "+it.Label, false)
		}
	})
}

func (a *App) openLivePanePicker() {
	panes := a.mux.List()
	if len(panes) == 0 {
		a.ui.setStatus("No live agent panes running — press n on Agents to spawn", true)
		return
	}
	items := make([]picker.Item, 0, len(panes))
	for _, raw := range panes {
		p := a.lib.enrichPaneInfo(raw)
		detail := p.Harness
		if p.TaskID != "" {
			detail = "◆ " + a.ui.taskTitleByID(p.TaskID)
		}
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title,
			Badge:  p.Status,
			Detail: a.mail.waitingMark(p.ID) + detail,
			Color:  "violet",
			Pane:   p.ID,
		})
	}
	a.openPicker("Pick Live Agent Pane", "Jump directly to any running pane (tab cycles)", items, func(it picker.Item) {
		a.jumpToPane(it.ID)
	})
}

func (a *App) jumpToPane(paneID string) {
	pane, ok := a.livePane(paneID)
	for _, p := range a.visibleWorkspacePanes() {
		if p.ID == paneID {
			pane = p
			ok = true
		}
	}
	a.openHostedPage(a.ui.panesPage(), agents.Jump(paneID))
	if ok {
		a.ui.setStatus("Focused pane -> "+pane.Title, false)
	}
}

func (a *App) openPomodoroPicker() {
	pomo, ok := a.ui.activePomodoro()
	pomoID := "pomo-default"
	curState := "stopped"
	title := "Pomodoro"
	if ok {
		pomoID = pomo.ID
		curState = pomo.StringProp("state")
		title = pomo.Title()
	}
	states := []struct {
		id, label, desc, color string
	}{
		{"focus", "Start Focus", "Begin / resume Pomodoro focus tint & countdown", "emerald"},
		{"break", "Start Break", "Switch to break tint & countdown", "amber"},
		{"paused", "Pause Timer", "Hold countdown in paused tint", "violet"},
		{"stopped", "Stop & Restore Theme", "Stop timer and restore normal theme colors", "muted"},
	}
	items := make([]picker.Item, 0, len(states)+len(a.ui.listOf("pomodoro")))
	for _, st := range states {
		badge := st.id
		if st.id == curState {
			badge = "active"
		}
		items = append(items, picker.Item{
			ID:     pomoID + "\x00" + st.id,
			Label:  st.label + " · " + title,
			Badge:  badge,
			Detail: st.desc,
			Color:  st.color,
		})
	}
	for _, p := range a.ui.listOf("pomodoro") {
		if p.ID == pomoID {
			continue
		}
		items = append(items, picker.Item{
			ID:     p.ID + "\x00focus",
			Label:  "Start " + p.Title(),
			Badge:  p.StringProp("state"),
			Detail: fmt.Sprintf("%dm focus / %dm break", p.IntProp("focusMinutes"), p.IntProp("breakMinutes")),
			Color:  "cyan",
		})
	}
	a.openPicker("Pick Pomodoro Mode / Timer", "Choose exact Pomodoro state (g p toggles)", items, func(it picker.Item) {
		parts := strings.SplitN(it.ID, "\x00", 2)
		if len(parts) != 2 {
			return
		}
		a.runAction("pomodoro.pick", map[string]any{"id": parts[0], "state": parts[1]})
	})
}

func (a *App) openPipelineJumpPicker() {
	if len(a.ui.listOf("pipeline")) == 0 {
		a.ui.setStatus("No pipelines defined yet — press n on Pipelines to create one", true)
		return
	}
	items := make([]picker.Item, 0, len(a.ui.listOf("pipeline")))
	active := a.pipelineChoice("pipeline")
	for _, pl := range a.ui.listOf("pipeline") {
		badge := pl.StringProp("status")
		col := "violet"
		if a.ui.onPage(pagePipelines) && pl.ID == active {
			badge = "active"
			col = "emerald"
		}
		items = append(items, picker.Item{
			ID:     pl.ID,
			Label:  pl.Title(),
			Badge:  badge,
			Detail: pl.StringProp("description"),
			Color:  col,
		})
	}
	a.openPicker("Pick Pipeline", "Jump directly to any pipeline (h/l cycles)", items, func(it picker.Item) {
		for _, pl := range a.ui.listOf("pipeline") {
			if pl.ID == it.ID {
				a.openHostedPage(pagePipelines, page.Show{Record: pl})
				a.ui.setStatus("Pipeline -> "+pl.Title(), false)
				return
			}
		}
	})
}

func (a *App) openAttachStepPicker(pipe domain.Record) {
	items := make([]picker.Item, 0, len(a.ui.listOf("step")))
	for _, stp := range a.ui.listOf("step") {
		kind := stp.StringProp("stepKind")
		if kind == "" {
			kind = "agent"
		}
		detail := stp.StringProp("harness")
		if detail == "" {
			detail = stp.StringProp("command")
		}
		if detail == "" {
			detail = stp.StringProp("prompt")
		}
		items = append(items, picker.Item{
			ID:     stp.ID,
			Label:  stp.Title(),
			Badge:  kind,
			Detail: detail,
			Color:  "cyan",
		})
	}
	a.openPicker("Attach Reusable Step -> "+pipe.Title(), "Pick a step or type a new step title to create & attach", items, func(it picker.Item) {
		a.runAction("pipeline.attach_step", map[string]any{
			"pipelineId": pipe.ID,
			"stepId":     it.ID,
		})
	})
	a.enablePickerCreate("step")
}

// pickerHub lends the pickers of nouns and records what this window can show and do.
func (a *App) pickerHub() pickerhub.Hub {
	ctx := context.Background()
	return pickerhub.New(pickerhub.Host{
		Schemas: a.ui.cachedSchemas, Count: a.ui.countOf, Pages: newPageSnapshot(a).PageTargets, Fields: a.ui.recordFields, Values: a.fieldItems,
		Record: a.lib.storedRecord, Register: a.resolveRegisterEntry, Spec: a.actionSpec,
		Records: func(q domain.Query) []domain.Record { recs, _ := a.store.List(ctx, q); return recs },
		Actions: func() []catalog.ActionSpec { return a.dispatcher.AllActionSpecs(ctx) },
		Keys:    func() map[string]string { return a.liveActionKeys(a.currentFacts()) },
		Pick:    a.openKeyedPicker, Form: a.openFormDialog, Refresh: a.refreshRevealedPicker, Close: a.closePicker,
		Started: func(mode string) { a.tellOpenModal(page.Command{Name: "start_mode", Arg: mode}) },
		Flat:    func(list string) { a.openFlatList(overlayKind(list)) },
		Goto:    func(place string) { a.switchPage(a.ui.shownPage(pageID(place))) },
		Table:   func(noun int) { a.openHostedPage(pageData, data.Noun(noun)) },
		Custom:  a.openCustomPage, Home: a.openHome, Relate: a.openRelatePicker, Create: a.createForm, Yank: a.performYank,
		Act: a.paletteAction, ActOn: a.paletteActionForTarget, Ask: a.askOrRun, Do: a.runAction, Bound: a.executeBoundAction,
	})
}

func (a *App) pickerAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	at := pickerhub.Place{Overlay: string(a.ui.currentOverlay())}
	at.Focused, _ = a.focusedRecord()
	if open, ok := a.over.activePickerPage(); ok {
		at.PickerID, at.Title = open.PickerID(), open.Title()
	}
	msg, err := a.pickerHub().Run(context.Background(), a.store, actionID, args, at)
	return dispatch.Result{Message: msg}, true, err
}
