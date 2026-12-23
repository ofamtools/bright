package app

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
)

// Universal pickers corresponding to every cycling action in bright:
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
	items := make([]pickerItem, 0, len(layouts))
	for _, l := range layouts {
		badge := "layout"
		col := "cyan"
		if a.ui.muxLayout == l.id {
			badge = "active"
			col = "emerald"
		}
		items = append(items, pickerItem{
			id:     l.id,
			label:  l.label,
			badge:  badge,
			detail: l.desc,
			color:  col,
		})
	}
	a.openPicker("Pick Multiplexer Layout", "Select layout directly (g L cycles)", items, func(it pickerItem) {
		a.ui.muxLayout = it.id
		a.ui.agentZoom = false
		a.runAction("record.set", map[string]any{"kind": "setting", "id": "mux.layout", "key": "value", "value": it.id})
		a.setStatus("Mux layout -> "+it.id, false)
	})
}

func (a *App) openThemePicker() {
	cur := "obsidian"
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.theme" && s.StringProp("value") != "" {
			cur = s.StringProp("value")
			break
		}
	}
	items := make([]pickerItem, 0, len(a.ui.cache.themes))
	for _, th := range a.ui.cache.themes {
		badge := "theme"
		col := "magenta"
		if th.ID == cur {
			badge = "active"
			col = "emerald"
		}
		detail := fmt.Sprintf("bg=%s accent=%s focus=%s", th.StringProp("bg"), th.StringProp("accent"), th.StringProp("focus"))
		items = append(items, pickerItem{
			id:     th.ID,
			label:  th.Title(),
			badge:  badge,
			detail: detail,
			color:  col,
		})
	}
	a.openPicker("Pick Color Theme", "Choose theme directly (g t cycles)", items, func(it pickerItem) {
		a.runAction("ui.theme.pick", map[string]any{"theme": it.id})
	})
}

func (a *App) openTaskStatusPicker(rec domain.Record) {
	cur := rec.StringProp("status")
	statuses := []struct {
		id, label, desc, color string
	}{
		{"todo", "Todo", "Queued / not started yet", "muted"},
		{"in_progress", "In Progress", "Actively being worked on", "cyan"},
		{"review", "Review", "Ready for verification or review", "violet"},
		{"blocked", "Blocked", "Waiting on dependency or owner input", "rose"},
		{"done", "Done", "Completed (cascades to subtasks if enabled)", "emerald"},
	}
	items := make([]pickerItem, 0, len(statuses))
	for _, st := range statuses {
		badge := st.id
		if st.id == cur {
			badge = "current"
		}
		items = append(items, pickerItem{
			id:     st.id,
			label:  st.label,
			badge:  badge,
			detail: st.desc,
			color:  st.color,
		})
	}
	a.openPicker("Set Status · "+rec.Title(), "Pick exact status directly (s cycles)", items, func(it pickerItem) {
		a.runAction("task.pick_status", map[string]any{"id": rec.ID, "status": it.id})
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
	items := make([]pickerItem, 0, len(prios))
	for _, p := range prios {
		badge := p.id
		if p.id == cur {
			badge = "current"
		}
		items = append(items, pickerItem{
			id:     p.id,
			label:  p.label,
			badge:  badge,
			detail: p.desc,
			color:  p.color,
		})
	}
	a.openPicker("Set Priority · "+rec.Title(), "Pick task priority directly", items, func(it pickerItem) {
		a.runAction("task.pick_priority", map[string]any{"id": rec.ID, "priority": it.id})
	})
}

func (a *App) openPageJumpPicker() {
	var items []pickerItem
	for _, p := range pageOrder {
		badge := "[" + p.num + "]"
		col := "cyan"
		if a.ui.page == p.id {
			badge = "active"
			col = "emerald"
		}
		items = append(items, pickerItem{
			id:     "page:" + string(p.id),
			label:  p.label,
			badge:  badge,
			detail: "Workspace page (g " + p.num + ")",
			color:  col,
		})
	}
	for _, cp := range a.customPagesList() {
		badge := cmp.Or(cp.StringProp("pageKind"), "page")
		if cp.BoolProp("pinned") {
			badge = "📌 " + badge
		}
		items = append(items, pickerItem{
			id:     "custom_page:" + cp.ID,
			label:  "▤ " + cp.Title(),
			badge:  badge,
			detail: cmp.Or(cp.StringProp("summary"), "Custom page ("+cp.ID+")"),
			color:  "violet",
		})
	}
	cfgTabs := []string{"Modes", "Bindings", "Themes", "Settings", "Profiles", "Schedules", "Pomodoros"}
	for i, name := range cfgTabs {
		items = append(items, pickerItem{
			id:     fmt.Sprintf("cfg:%d", i),
			label:  "Config · " + name,
			badge:  "config",
			detail: "Jump directly to Config > " + name,
			color:  "blue",
		})
	}
	for i, sc := range a.ui.cache.schemas {
		cnt := a.ui.cache.counts[sc.Kind]
		items = append(items, pickerItem{
			id:     fmt.Sprintf("data:%d", i),
			label:  fmt.Sprintf("Data · %s %s", sc.Icon, sc.Kind),
			badge:  fmt.Sprintf("%d", cnt),
			detail: sc.Plural,
			color:  sc.Color,
		})
	}
	a.openPicker("Jump to Page, Config Tab, or Data Noun", "Fuzzy jump anywhere ([ / ] cycles pages)", items, func(it pickerItem) {
		switch {
		case strings.HasPrefix(it.id, "custom_page:"):
			a.openCustomPage(strings.TrimPrefix(it.id, "custom_page:"))
		case strings.HasPrefix(it.id, "page:"):
			target := pageID(strings.TrimPrefix(it.id, "page:"))
			a.ui.page = target
			a.setStatus("Page -> "+string(target), false)
		case strings.HasPrefix(it.id, "cfg:"):
			var idx int
			_, _ = fmt.Sscanf(it.id, "cfg:%d", &idx)
			a.ui.page = pageConfig
			a.ui.cfgTabIdx = idx
			a.ui.cfgRowIdx = 0
			a.setStatus("Config -> "+it.label, false)
		case strings.HasPrefix(it.id, "data:"):
			var idx int
			_, _ = fmt.Sscanf(it.id, "data:%d", &idx)
			a.ui.page = pageData
			a.ui.dataKindIdx = idx
			a.ui.dataRowIdx = 0
			a.ui.dataSidebar = false
			a.setStatus("Data -> "+it.label, false)
		}
	})
}

func (a *App) openLivePanePicker() {
	panes := a.mux.List()
	if len(panes) == 0 {
		a.setStatus("No live agent panes running — press n on Agents to spawn", true)
		return
	}
	items := make([]pickerItem, 0, len(panes))
	for _, raw := range panes {
		p := a.enrichPaneInfo(raw)
		detail := p.Harness
		if p.TaskID != "" {
			detail = "◆ " + a.taskTitleByID(p.TaskID)
		}
		items = append(items, pickerItem{
			id:     p.ID,
			label:  p.Title,
			badge:  p.Status,
			detail: detail,
			color:  "violet",
		})
	}
	a.openPicker("Pick Live Agent Pane", "Jump directly to any running pane (tab cycles)", items, func(it pickerItem) {
		a.jumpToPane(it.id)
	})
}

func (a *App) jumpToPane(paneID string) {
	all := a.mux.List()
	a.ui.page = pageAgents
	a.ui.agentContextFocus = false
	vis := a.visibleWorkspacePanes()
	for i, p := range vis {
		if p.ID == paneID {
			a.ui.agentIdx = i
			a.setStatus("Focused pane -> "+p.Title, false)
			return
		}
	}
	// Clear workspace filter if the chosen pane belongs to another task workspace.
	a.ui.agentWorkspaceTask = ""
	for i, p := range all {
		if p.ID == paneID {
			a.ui.agentIdx = i
			a.setStatus("Focused pane -> "+p.Title, false)
			return
		}
	}
}

func (a *App) openPomodoroPicker() {
	pomo, ok := a.activePomodoro()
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
	items := make([]pickerItem, 0, len(states)+len(a.ui.cache.pomodoros))
	for _, st := range states {
		badge := st.id
		if st.id == curState {
			badge = "active"
		}
		items = append(items, pickerItem{
			id:     pomoID + "\x00" + st.id,
			label:  st.label + " · " + title,
			badge:  badge,
			detail: st.desc,
			color:  st.color,
		})
	}
	for _, p := range a.ui.cache.pomodoros {
		if p.ID == pomoID {
			continue
		}
		items = append(items, pickerItem{
			id:     p.ID + "\x00focus",
			label:  "Start " + p.Title(),
			badge:  p.StringProp("state"),
			detail: fmt.Sprintf("%dm focus / %dm break", p.IntProp("focusMinutes"), p.IntProp("breakMinutes")),
			color:  "cyan",
		})
	}
	a.openPicker("Pick Pomodoro Mode / Timer", "Choose exact Pomodoro state (g p toggles)", items, func(it pickerItem) {
		parts := strings.SplitN(it.id, "\x00", 2)
		if len(parts) != 2 {
			return
		}
		a.runAction("pomodoro.pick", map[string]any{"id": parts[0], "state": parts[1]})
	})
}

func (a *App) openPipelineJumpPicker() {
	if len(a.ui.cache.pipelines) == 0 {
		a.setStatus("No pipelines defined yet — press n on Pipelines to create one", true)
		return
	}
	items := make([]pickerItem, 0, len(a.ui.cache.pipelines))
	for i, pl := range a.ui.cache.pipelines {
		badge := pl.StringProp("status")
		col := "violet"
		if a.ui.page == pagePipelines && clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines)) == i {
			badge = "active"
			col = "emerald"
		}
		items = append(items, pickerItem{
			id:     pl.ID,
			label:  pl.Title(),
			badge:  badge,
			detail: pl.StringProp("description"),
			color:  col,
		})
	}
	a.openPicker("Pick Pipeline", "Jump directly to any pipeline (h/l cycles)", items, func(it pickerItem) {
		a.ui.page = pagePipelines
		a.ui.pipeFocusSteps = false
		for i, pl := range a.ui.cache.pipelines {
			if pl.ID == it.id {
				a.ui.pipeIdx = i
				a.ui.pipeRunIdx = 0
				a.ui.pipeStepIdx = 0
				a.setStatus("Pipeline -> "+pl.Title(), false)
				return
			}
		}
	})
}

func (a *App) openAttachStepPicker(pipe domain.Record) {
	items := make([]pickerItem, 0, len(a.ui.cache.steps))
	for _, stp := range a.ui.cache.steps {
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
		items = append(items, pickerItem{
			id:     stp.ID,
			label:  stp.Title(),
			badge:  kind,
			detail: detail,
			color:  "cyan",
		})
	}
	a.openPicker("Attach Reusable Step -> "+pipe.Title(), "Pick a step or type a new step title to create & attach", items, func(it pickerItem) {
		a.runAction("pipeline.attach_step", map[string]any{
			"pipelineId": pipe.ID,
			"stepId":     it.id,
		})
	})
	a.enablePickerCreate("step")
}
