// Package agents is the Agents page: the live terminals of one task's workspace, or of all
// tasks, with the task and artifacts of the selected pane in a sidebar. The shell owns the
// terminals: this page only says where they go.
package agents

import (
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type Page struct {
	task string // the workspace, or "" for all panes
	// pane and artifact are the selected rows. They keep a row that is out of range for
	// when its list grows again.
	pane, artifact   int
	back             string    // the pane to select once it is listed, after an update
	artifacts        list.List // the scroll position of the sidebar
	lastW, lastH     int
	sidebar          bool // the sidebar has the focus, not the terminals
	zoomed           bool
	pinnedStages     map[string]string // runId -> pinned stage paneId for single-slot stack
	paneOrder        map[string]int    // per-pane immediate reading-order values (10, 20, 30, ...)
	noiseFree        map[string]bool   // per-pane explicit Noise-Free override (falls back to ui.pane_noise_free_default)
	noiseFreeScroll  map[string]int    // per-pane lines scrolled up from bottom (0 = pinned to bottom)
	sideDockOverride int               // 0 follow ui.agents_side_dock, 1 force show, -1 force hide
	sideDockFocus    bool              // true while focus is inside the side-pane dock
	sideDockIdx      int               // selected row inside the side-pane dock
}

// Spec registers the page and its empty-slot enter key.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{
				pinnedStages:    map[string]string{},
				paneOrder:       map[string]int{},
				noiseFree:       map[string]bool{},
				noiseFreeScroll: map[string]int{},
			}
		},
		Keys: []page.Key{
			{Name: "enter", Mode: "normal", When: "emptySlot==true", EndsCount: true, Intent: page.Command{Name: "spawn_terminal"}},
			{Name: "<", Mode: "normal", When: "focus==terminals && pipelineSlot==true", EndsCount: true, Intent: page.Command{Name: "stage_prev"}},
			{Name: ">", Mode: "normal", When: "focus==terminals && pipelineSlot==true", EndsCount: true, Intent: page.Command{Name: "stage_next"}},
			{Name: "<", Mode: "normal", When: "focus==terminals && emptySlot!=true && pipelineSlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_prev"}},
			{Name: ">", Mode: "normal", When: "focus==terminals && emptySlot!=true && pipelineSlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_next"}},
			{Name: "alt+h", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_prev"}},
			{Name: "alt+left", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_prev"}},
			{Name: "alt+l", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_next"}},
			{Name: "alt+right", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "pane_swap_next"}},
			{Name: "D", Mode: "normal", When: "focus!=sidebar", EndsCount: true, Intent: page.Command{Name: "toggle_side_dock"}},
			{Name: "N", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "toggle_noise_free"}},
			{Name: "J", Mode: "normal", When: "focus==terminals && noiseFree==true", EndsCount: true, Intent: page.Command{Name: "noise_free_scroll_down"}},
			{Name: "K", Mode: "normal", When: "focus==terminals && noiseFree==true", EndsCount: true, Intent: page.Command{Name: "noise_free_scroll_up"}},
		},
	}
}

// Workspace is the intent that shows the panes of one task, or all panes without one.
func Workspace(taskID string) page.Intent {
	return page.Show{Record: domain.Record{Kind: "task", ID: taskID}}
}

// Jump is the intent that focuses a pane, in the workspace of all panes if the current one
// does not have it.
func Jump(paneID string) page.Intent {
	return page.Show{Record: domain.Record{Kind: "pane", ID: paneID}}
}

// Pane is the command that selects the pane at row, whichever side has the focus.
func Pane(row int) page.Command { return page.Command{Name: "pane", N: row} }

// Terminals and Sidebar are the commands that focus one side of the page.
func Terminals() page.Command { return page.Command{Name: "terminals"} }
func Sidebar() page.Command   { return page.Command{Name: "sidebar"} }

// Zoom is the command that switches between the selected pane alone and all of them, and
// Unzoom shows all.
func Zoom() page.Command   { return page.Command{Name: "zoom"} }
func Unzoom() page.Command { return page.Command{Name: "unzoom"} }

// hasEmptySlot reports whether the workspace currently exposes a focusable "+ New Terminal"
// slot: always when empty (n == 0), and in 2x2 grid mode when the last page has 3 panes
// leaving the 4th quadrant blank.
func (p *Page) hasEmptySlot(n int, layout string) bool {
	if n == 0 {
		return true
	}
	if p.zoomed {
		return false
	}
	if layout != "" && layout != "grid" {
		return false
	}
	return n%pageSize == 3
}

func (p *Page) slotCount(n int, layout string) int {
	if p.hasEmptySlot(n, layout) {
		return n + 1
	}
	return n
}

func (p *Page) onEmptySlot(n int, layout string) bool {
	if !p.hasEmptySlot(n, layout) {
		return false
	}
	if n == 0 {
		return true
	}
	return clamp(p.pane, p.slotCount(n, layout)) == n
}

func paneRecordForScope(pane page.Pane) domain.Record {
	rec := pane.Record
	if pane.Task != "" && strings.TrimSpace(rec.StringProp("taskId")) == "" {
		props := make(map[string]any, len(rec.Props)+1)
		for k, v := range rec.Props {
			props[k] = v
		}
		props["taskId"] = pane.Task
		rec.Props = props
	}
	return rec
}

func (p *Page) workspacePanesFor(taskID string, s page.Snapshot) []page.Pane {
	panes := s.Workspace(taskID)
	if len(panes) > 0 {
		activeOnly := make([]page.Pane, 0, len(panes))
		for _, pane := range panes {
			if isPendingOrArchivedPane(pane, s) {
				continue
			}
			activeOnly = append(activeOnly, pane)
		}
		panes = activeOnly
	}
	if _, ok := page.ActiveScope(s); ok {
		filtered := make([]page.Pane, 0, len(panes))
		for _, pane := range panes {
			if page.ScopeMatches(s, paneRecordForScope(pane)) {
				filtered = append(filtered, pane)
			}
		}
		panes = filtered
	}
	if s.Flag("ui.agents_pipeline_single_slot", true) && len(panes) > 1 {
		hasRun := false
		recs := make([]domain.Record, len(panes))
		byID := make(map[string]page.Pane, len(panes))
		for i, pane := range panes {
			recs[i] = pane.Record
			byID[pane.Record.ID] = pane
			if strings.TrimSpace(pane.Record.StringProp("runId")) != "" {
				hasRun = true
			}
		}
		if hasRun {
			slots := domain.GroupPipelinePaneSlots(recs, p.pinnedStages)
			out := make([]page.Pane, 0, len(slots))
			for _, sl := range slots {
				if pane, ok := byID[sl.Primary().ID]; ok {
					out = append(out, pane)
				}
			}
			panes = out
		}
	}
	return p.sortWorkspacePanes(panes, s)
}

func (p *Page) pipelineSlotFor(paneID string, s page.Snapshot) (domain.PipelineSlotGroup, bool) {
	if paneID == "" || !s.Flag("ui.agents_pipeline_single_slot", true) {
		return domain.PipelineSlotGroup{}, false
	}
	panes := s.Workspace(p.task)
	recs := make([]domain.Record, len(panes))
	for i, pane := range panes {
		recs[i] = pane.Record
	}
	slots := domain.GroupPipelinePaneSlots(recs, p.pinnedStages)
	if idx, _, ok := domain.FindPipelineSlotByPane(slots, paneID); ok && slots[idx].IsPipeline && slots[idx].StageCount() > 1 {
		return slots[idx], true
	}
	return domain.PipelineSlotGroup{}, false
}

func (p *Page) workspacePanes(s page.Snapshot) []page.Pane {
	return p.workspacePanesFor(p.task, s)
}

func (p *Page) paneArtifacts(pane page.Pane, s page.Snapshot) []domain.Record {
	arts := s.Artifacts(pane.Record.ID, pane.Task)
	if _, ok := page.ActiveScope(s); !ok {
		return arts
	}
	out := make([]domain.Record, 0, len(arts))
	for _, rec := range arts {
		if page.ScopeMatches(s, rec) {
			out = append(out, rec)
		}
	}
	return out
}

func (p *Page) effectiveLayout(s page.Snapshot) string {
	if sc, ok := page.ActiveScope(s); ok {
		switch layout := strings.ToLower(strings.TrimSpace(sc.Layout)); layout {
		case "grid", "columns", "stack", "focus":
			return layout
		}
	}
	return s.PaneLayout()
}

// Facts puts the workspace's task in Extra["workspace"].
func (p *Page) Facts(s page.Snapshot) page.Facts {
	panes := p.workspacePanes(s)
	n := len(panes)
	layout := p.effectiveLayout(s)
	slots := p.slotCount(n, layout)
	empty := p.onEmptySlot(n, layout) && !p.sidebar
	f := page.Facts{
		Pane:   p.pane,
		Cursor: p.paneCursor(n, slots, layout),
		Extra:  map[string]string{"focus": "terminals", "workspace": p.task},
	}
	if p.sidebar {
		f.Extra["focus"] = "sidebar"
	}
	if p.zoomed {
		f.Extra["zoomed"] = "true"
	}
	if empty {
		f.Extra["emptySlot"] = "true"
		return f
	}
	if n == 0 {
		return f
	}
	pane := panes[clamp(p.pane, n)]
	f.Focused, f.HasFocused = pane.Record, true
	kids := p.sideDockPanes(pane.Record.ID, s)
	dockVisible := p.sideDockVisible(s) && len(kids) > 0
	if dockVisible {
		f.Extra["sideDock"] = "true"
	}
	if !p.sidebar && p.sideDockFocus && dockVisible {
		f.Extra["focus"] = "side_dock"
		idx := clamp(p.sideDockIdx, len(kids))
		f.Focused = kids[idx]
		f.Cursor = page.Cursor{
			At: idx, Size: len(kids), Chrome: 4, RowHeight: 1,
			ViewTop: 0, ViewBottom: len(kids) - 1, HasViewport: true,
		}
		return f
	}
	if !p.sidebar {
		if _, ok := p.pipelineSlotFor(pane.Record.ID, s); ok {
			f.Extra["pipelineSlot"] = "true"
		}
		if p.isNoiseFree(pane.Record.ID, s) {
			f.Extra["noiseFree"] = "true"
		}
	}
	if p.sidebar {
		arts := p.paneArtifacts(pane, s)
		vt, vb := p.artifacts.ViewRange(len(arts))
		f.Cursor = page.Cursor{
			At: p.artifact, Size: len(arts), Chrome: 10, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		if len(arts) > 0 {
			f.Focused = arts[clamp(p.artifact, len(arts))]
		}
	}
	return f
}

func (p *Page) terminalViewRange(n int, layout string) (int, int) {
	if n == 0 {
		return 0, 0
	}
	if p.zoomed || layout == "focus" {
		active := clamp(p.pane, n)
		return active, active
	}
	slots := p.slotCount(n, layout)
	active := clamp(p.pane, slots)
	start, end := 0, n
	if n > pageSize {
		start = active - active%pageSize
		end = min(start+pageSize, n)
	}
	count := end - start
	if p.hasEmptySlot(n, layout) && end == n && count < pageSize {
		end++
	}
	return start, max(start, end-1)
}

// paneCursor is the cursor over slots (panes plus any empty "+ New Terminal" slot).
func (p *Page) paneCursor(n, slots int, layout string) page.Cursor {
	vt, vb := p.terminalViewRange(n, layout)
	c := page.Cursor{
		At: p.pane, Size: slots, Chrome: 3, RowHeight: 1000, // one row fills the page
		ViewTop: vt, ViewBottom: vb, HasViewport: true,
	}
	switch {
	case p.zoomed:
	case layout == "" || layout == "grid":
		c.Columns, c.RowHeight = 2, 10
	case layout == "columns":
		c.Columns = max(1, min(slots, 4))
	}
	return c
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if _, settles := in.(page.Settle); !settles {
		p.back = ""
	}
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		if p.sidebar && len(p.workspacePanes(s)) > 0 {
			p.artifact = in.Index
			if p.lastW > 0 && p.lastH > 0 {
				p.settle(page.Settle{W: p.lastW, H: p.lastH, Scrolloff: p.artifacts.Scrolloff()}, s)
			}
		} else if p.sideDockFocus && p.sideDockVisible(s) && len(p.activeSideDockPanes(s)) > 0 {
			p.sideDockIdx = in.Index
		} else {
			p.pane = in.Index
			p.sideDockFocus = false
			p.sideDockIdx = 0
		}
	case page.Column:
		if !p.sidebar && !p.sideDockFocus {
			slots := p.slotCount(len(p.workspacePanes(s)), p.effectiveLayout(s))
			p.pane = clamp(clamp(p.pane, slots)+in.Step, slots)
			p.sideDockIdx = 0
		}
	case page.Window:
		if in.Vertical {
			return p.windowVertical(in.Step, s)
		}
		return p.window(in.Step)
	case page.Click:
		return p.click(in, s)
	case page.Wheel:
		p.wheel(in, s)
	case page.Show:
		p.show(in.Record, s)
	case page.Settle:
		p.settle(in, s)
	}
	return nil
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "pane":
		p.pane = c.N
		p.sideDockFocus = false
		p.sideDockIdx = 0
	case "terminals":
		p.sidebar = false
		p.sideDockFocus = false
	case "sidebar":
		p.sidebar = true
		p.sideDockFocus = false
	case "side_dock":
		if p.sideDockVisible(s) && len(p.activeSideDockPanes(s)) > 0 {
			p.sidebar = false
			p.sideDockFocus = true
		}
	case "toggle_side_dock":
		if p.sideDockVisible(s) {
			p.sideDockOverride = -1
			p.sideDockFocus = false
			return []page.Effect{page.Status{Text: "Side-pane dock hidden (press D to show)"}}
		}
		p.sideDockOverride = 1
		return []page.Effect{page.Status{Text: "Side-pane dock shown (press D to hide)"}}
	case "toggle_noise_free":
		panes := p.workspacePanes(s)
		if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
			return nil
		}
		cur := panes[clamp(p.pane, len(panes))]
		if p.toggleNoiseFree(cur.Record.ID, s) {
			return []page.Effect{page.Status{Text: "Noise-Free view on (N live · J/K scroll · g , settings)"}}
		}
		return []page.Effect{page.Status{Text: "Live terminal view (N noise-free)"}}
	case "noise_free_scroll_up", "noise_free_scroll_down":
		panes := p.workspacePanes(s)
		if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
			return nil
		}
		cur := panes[clamp(p.pane, len(panes))]
		if !p.isNoiseFree(cur.Record.ID, s) {
			return nil
		}
		step := c.N
		if step <= 0 {
			step = defaultNoiseFreeScrollStep
		}
		if c.Name == "noise_free_scroll_down" {
			step = -step
		}
		p.scrollNoiseFree(cur.Record.ID, step, s)
	case "zoom":
		p.zoomed = !p.zoomed
	case "unzoom":
		p.zoomed = false
	case "spawn_terminal":
		return []page.Effect{page.QuickTerminal{TaskID: p.task}}
	case "pane_swap_prev":
		return p.swapPane(-max(1, c.N), s)
	case "pane_swap_next":
		return p.swapPane(max(1, c.N), s)
	case "stage_prev", "stage_next":
		panes := p.workspacePanes(s)
		if len(panes) == 0 {
			return nil
		}
		cur := panes[clamp(p.pane, len(panes))]
		if sl, ok := p.pipelineSlotFor(cur.Record.ID, s); ok {
			delta := 1
			if c.Name == "stage_prev" {
				delta = -1
			}
			next := sl.CycleStage(delta)
			if p.pinnedStages == nil {
				p.pinnedStages = map[string]string{}
			}
			p.pinnedStages[sl.RunID] = next.Primary().ID
			return []page.Effect{page.Status{Text: "Pipeline stage " + next.StageLabel() + " · " + next.Primary().Title()}}
		}
	}
	return nil
}

func (p *Page) window(step int) []page.Effect {
	if step > 0 {
		p.sidebar = true
		p.sideDockFocus = false
		return []page.Effect{page.Status{Text: "Focus -> Pane Context & Artifacts"}}
	}
	if p.sidebar {
		p.sidebar = false
		return []page.Effect{page.Status{Text: "Focus -> Agents Terminals"}}
	}
	return nil
}

func (p *Page) windowVertical(step int, s page.Snapshot) []page.Effect {
	if step > 0 {
		if !p.sidebar && !p.sideDockFocus && p.sideDockVisible(s) && len(p.activeSideDockPanes(s)) > 0 {
			p.sideDockFocus = true
			return []page.Effect{page.Status{Text: "Focus -> Side-Pane Dock"}}
		}
		return nil
	}
	if step < 0 && p.sideDockFocus {
		p.sideDockFocus = false
		return []page.Effect{page.Status{Text: "Focus -> Agents Terminals"}}
	}
	return nil
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "pane_slot", "noise_free":
		panes := p.workspacePanes(s)
		p.sidebar = false
		p.sideDockFocus = false
		if len(panes) > 0 {
			idx := in.Index
			if in.ID != "" {
				if found := slices.IndexFunc(panes, func(pane page.Pane) bool { return pane.Record.ID == in.ID }); found >= 0 {
					idx = found
				}
			}
			p.pane = clamp(idx, len(panes))
			p.sideDockIdx = 0
		}
	case "empty_slot":
		panes := p.workspacePanes(s)
		slots := p.slotCount(len(panes), p.effectiveLayout(s))
		p.sidebar = false
		p.sideDockFocus = false
		if slots > 0 {
			p.pane = clamp(in.Index, slots)
		} else {
			p.pane = 0
		}
	case "region":
		switch in.ID {
		case "sidebar":
			p.sidebar = true
			p.sideDockFocus = false
		case "terminals":
			p.sidebar = false
			p.sideDockFocus = false
		case "side_dock":
			if p.sideDockVisible(s) && len(p.activeSideDockPanes(s)) > 0 {
				p.sidebar = false
				p.sideDockFocus = true
			}
		}
	case "side_dock_pane":
		kids := p.activeSideDockPanes(s)
		if p.sideDockVisible(s) && len(kids) > 0 {
			p.sidebar = false
			p.sideDockFocus = true
			idx := in.Index
			if in.ID != "" {
				if found := slices.IndexFunc(kids, func(rec domain.Record) bool { return rec.ID == in.ID }); found >= 0 {
					idx = found
				}
			}
			p.sideDockIdx = clamp(idx, len(kids))
		}
	case "artifact":
		panes := p.workspacePanes(s)
		p.sidebar = true
		p.sideDockFocus = false
		if len(panes) > 0 {
			pane := panes[clamp(p.pane, len(panes))]
			arts := p.paneArtifacts(pane, s)
			if len(arts) > 0 {
				p.artifact = clamp(in.Index, len(arts))
				if p.lastW > 0 && p.lastH > 0 {
					p.settle(page.Settle{W: p.lastW, H: p.lastH, Scrolloff: p.artifacts.Scrolloff()}, s)
				}
			}
		}
	case "term":
		if in.ID != "" {
			panes := p.workspacePanesFor(p.task, s)
			if idx := slices.IndexFunc(panes, func(pane page.Pane) bool { return pane.Record.ID == in.ID }); idx >= 0 {
				p.sidebar = false
				p.sideDockFocus = false
				p.pane = idx
				p.sideDockIdx = 0
			}
		}
	}
	return nil
}

func (p *Page) wheel(in page.Wheel, s page.Snapshot) {
	if in.Delta == 0 {
		return
	}
	paneID := in.ID
	if paneID == "" {
		panes := p.workspacePanes(s)
		if len(panes) > 0 && !p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
			paneID = panes[clamp(p.pane, len(panes))].Record.ID
		}
	}
	if in.Kind == "noise_free" || p.isNoiseFree(paneID, s) {
		// Wheel up has negative Delta -> increase scrollback offset from bottom.
		p.scrollNoiseFree(paneID, -in.Delta*defaultNoiseFreeScrollStep, s)
	}
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "task" {
		p.task, p.pane = rec.ID, 0
		p.sideDockFocus = false
		p.sideDockIdx = 0
		return
	}
	p.sidebar = false
	p.sideDockFocus = false
	if rec.Kind == "pane" {
		for _, wp := range s.Workspace("") {
			if wp.Record.ID == rec.ID {
				if rid := strings.TrimSpace(wp.Record.StringProp("runId")); rid != "" {
					if p.pinnedStages == nil {
						p.pinnedStages = map[string]string{}
					}
					p.pinnedStages[rid] = rec.ID
				}
				break
			}
		}
	}
	is := func(pane page.Pane) bool { return pane.Record.ID == rec.ID }
	at := slices.IndexFunc(p.workspacePanesFor(p.task, s), is)
	if at < 0 {
		p.task = ""
		at = slices.IndexFunc(p.workspacePanesFor("", s), is)
	}
	if at >= 0 {
		p.pane = at
	}
}

// settle keeps pane cursor in range when panes exit and scrolls the sidebar to its cursor.
func (p *Page) settle(size page.Settle, s page.Snapshot) {
	if size.W > 0 && size.H > 0 {
		p.lastW, p.lastH = size.W, size.H
	}
	p.settleNoiseFreeScroll(size.W, size.H, s)
	p.artifacts.SetScrolloff(size.Scrolloff)
	p.goBack(s)
	panes := p.workspacePanes(s)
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
	_, side, ok := p.split(size.W, size.H)
	if !ok || side == 0 || len(panes) == 0 || p.onEmptySlot(len(panes), layout) {
		return
	}
	pane := panes[clamp(p.pane, len(panes))]
	n := len(p.paneArtifacts(pane, s))
	if n == 0 {
		return
	}
	h := size.H - 1
	lines, _ := taskLines(pane.Task, h, s)
	_, first := artifactRows(len(lines), h)
	if first >= h-1 {
		p.artifacts.Reset()
		return
	}
	p.artifacts.Select(p.artifact, n)
	p.artifacts.Settle(n, h-1-first)
}

func clamp(i, n int) int { return max(0, min(i, n-1)) }
