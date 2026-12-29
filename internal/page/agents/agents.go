// Package agents is the Agents page: the live terminals of one task's workspace, or of all
// tasks, with the task and artifacts of the selected pane in a sidebar. The shell owns the
// terminals: this page only says where they go. How its chrome looks is in view.json.
package agents

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/list"
)

type Page struct {
	host          *declarative.Host
	emptySlotHost *declarative.Host
	sidebarHost   *declarative.Host
	sideDockHost  *declarative.Host
	focusListHost *declarative.Host
	dockHost      *declarative.Host

	task string // the workspace, or "" for all panes
	// pane and artifact are the selected rows. They keep a row that is out of range for
	// when its list grows again.
	pane, artifact   int
	back             string // the pane to select once it is listed, after an update
	stay             string // the selected pane, listed while it is selected even if it is not active
	lastW, lastH     int
	scrolloff        int
	sidebar          bool // the sidebar has the focus, not the terminals
	zoomed           bool
	pinnedStages     map[string]string // runId -> pinned stage paneId for single-slot stack
	paneOrder        map[string]int    // per-pane immediate reading-order values (10, 20, 30, ...)
	noiseFree        map[string]bool   // per-pane explicit Noise-Free override (falls back to ui.pane_noise_free_default)
	noiseFreeScroll  map[string]int    // per-pane lines scrolled up from bottom (0 = pinned to bottom)
	sideDockOverride int               // 0 follow ui.agents_side_dock, 1 force show, -1 force hide
	sideDockScope    string            // "" follow ui.agents_dock_scope, "all_active", or "side_panes"
	sideDockFocus    bool              // true while focus is inside the dock
	sideDockIdx      int               // selected row inside the dock

	// Nested pane navigation state (active when ui.nested_pane_nav is enabled).
	nestedFocus    string // "", "nav", "tabbar", "stage"
	stageTab       string // "", "live", "overview", "artifacts", "grid"
	navKey         string // selected panenav.Item.Key in the left rail
	navPaneID      string // selected pane ID shown in the Focus stage
	navScroll      int    // left rail scroll offset
	includeClosed  bool   // include closed panes in the left rail
	overviewScroll int    // scroll offset in the Overview stage tab

	// Per-frame declarative sub-host view state.
	drawW, drawH      int
	drawLive          bool
	emptySlot         emptySlotSpec
	sidebarPane       page.Pane
	sidebarArts       []domain.Record
	sidebarH          int
	sideDockRows      []sideDockRow
	sideDockCount     int
	sideDockFocused   bool
	sideDockOverflow  string
	sideDockScopeMode string
	focusListRows     []focusListRow
	dockItems         []dockItem
}

type kept struct {
	Task      string            `json:"task,omitempty"`
	Pane      string            `json:"pane,omitempty"`
	At        int               `json:"at,omitempty"`
	Artifact  list.Kept         `json:"artifact"`
	Sidebar   bool              `json:"sidebar,omitempty"`
	Zoomed    bool              `json:"zoomed,omitempty"`
	Stages    map[string]string `json:"stages,omitempty"`
	Order     map[string]int    `json:"order,omitempty"`
	NoiseFree map[string]bool   `json:"noiseFree,omitempty"`
	NoiseAt   map[string]int    `json:"noiseAt,omitempty"`
	Dock      int               `json:"dock,omitempty"`
	DockScope string            `json:"dockScope,omitempty"`
	DockFocus bool              `json:"dockFocus,omitempty"`
	DockAt    int               `json:"dockAt,omitempty"`
	StageTab  string            `json:"stageTab,omitempty"`
	NavKey    string            `json:"navKey,omitempty"`
}

// Spec registers the page and its empty-slot enter key.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			p := &Page{
				pinnedStages:    map[string]string{},
				paneOrder:       map[string]int{},
				noiseFree:       map[string]bool{},
				noiseFreeScroll: map[string]int{},
			}
			p.initHosts()
			return p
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
			{Name: "alt+d", Mode: "normal", When: "focus!=sidebar", EndsCount: true, Intent: page.Command{Name: "toggle_side_dock_scope"}},
			{Name: "N", Mode: "normal", When: "focus==terminals && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "toggle_noise_free"}},
			{Name: "J", Mode: "normal", When: "focus==terminals && noiseFree==true", EndsCount: true, Intent: page.Command{Name: "noise_free_scroll_down"}},
			{Name: "K", Mode: "normal", When: "focus==terminals && noiseFree==true", EndsCount: true, Intent: page.Command{Name: "noise_free_scroll_up"}},
			// Nested Live Panes rail + Focus Stage keys (active only when ui.nested_pane_nav == true).
			{Name: "tab", Mode: "normal", When: "nestedNav==true", EndsCount: true, Intent: page.Command{Name: "stage_tab_next"}},
			{Name: "backtab", Mode: "normal", When: "nestedNav==true", EndsCount: true, Intent: page.Command{Name: "stage_tab_prev"}},
			{Name: "esc", Mode: "normal", When: "nestedNav==true", EndsCount: true, Intent: page.Command{Name: "esc"}},
			{Name: "enter", Mode: "normal", When: "nestedNav==true && nestedFocus==nav", EndsCount: true, Intent: page.Command{Name: "nested_enter"}},
			{Name: "h", Mode: "normal", When: "nestedNav==true && nestedFocus==nav", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "left", Mode: "normal", When: "nestedNav==true && nestedFocus==nav", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "l", Mode: "normal", When: "nestedNav==true && nestedFocus==nav", EndsCount: true, Intent: page.Command{Name: "nested_right"}},
			{Name: "right", Mode: "normal", When: "nestedNav==true && nestedFocus==nav", EndsCount: true, Intent: page.Command{Name: "nested_right"}},
			{Name: "h", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "left", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "l", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_right"}},
			{Name: "right", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_right"}},
			{Name: "j", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_down"}},
			{Name: "down", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_down"}},
			{Name: "enter", Mode: "normal", When: "nestedNav==true && nestedFocus==tabbar", EndsCount: true, Intent: page.Command{Name: "nested_down"}},
			{Name: "h", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab!=grid", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "left", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab!=grid", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "h", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==grid && gridAtLeft==true", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "left", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==grid && gridAtLeft==true", EndsCount: true, Intent: page.Command{Name: "nested_left"}},
			{Name: "k", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==live", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "up", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==live", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "k", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==overview && overviewAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "up", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==overview && overviewAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "k", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==artifacts && artifactsAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "up", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==artifacts && artifactsAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "k", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==grid && gridAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "up", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==grid && gridAtTop==true", EndsCount: true, Intent: page.Command{Name: "nested_up"}},
			{Name: "enter", Mode: "normal", When: "nestedNav==true && nestedFocus==stage && stageTab==live && emptySlot!=true", EndsCount: true, Intent: page.Command{Name: "stage_attach"}},
		},
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	sf := p.sidebarHost.Facts(s)
	k := kept{
		Task: p.task, Pane: p.back, At: p.pane, Sidebar: p.sidebar, Zoomed: p.zoomed,
		Stages: p.pinnedStages, Order: p.paneOrder, NoiseFree: p.noiseFree, NoiseAt: p.noiseFreeScroll,
		Dock: p.sideDockOverride, DockScope: p.sideDockScope, DockFocus: p.sideDockFocus, DockAt: p.sideDockIdx,
		StageTab: p.stageTab, NavKey: p.navKey,
		Artifact: list.Kept{At: p.artifact, Top: sf.Cursor.ViewTop},
	}
	if panes := p.workspacePanes(s); len(panes) > 0 && !p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		on := panes[clamp(p.pane, len(panes))]
		k.Pane = on.Record.ID
		if arts := p.paneArtifacts(on, s); len(arts) > 0 {
			k.Artifact.ID = arts[clamp(p.artifact, len(arts))].Ref().String()
		}
	}
	if nestedNavEnabled(s) && p.navPaneID != "" {
		k.Pane = p.navPaneID
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.task, p.pane, p.sidebar, p.zoomed = k.Task, max(0, k.At), k.Sidebar, k.Zoomed
	maps.Copy(p.pinnedStages, k.Stages)
	maps.Copy(p.paneOrder, k.Order)
	maps.Copy(p.noiseFree, k.NoiseFree)
	maps.Copy(p.noiseFreeScroll, k.NoiseAt)
	p.sideDockOverride, p.sideDockScope, p.sideDockFocus, p.sideDockIdx = max(-1, min(k.Dock, 1)), k.DockScope, k.DockFocus, max(0, k.DockAt)
	p.stageTab, p.navKey, p.navPaneID = normalizeStageTab(k.StageTab), k.NavKey, k.Pane
	p.artifact = max(0, k.Artifact.At)
	p.back, p.stay = k.Pane, k.Pane
	p.goBack(s)
	if panes := p.workspacePanes(s); k.Pane != "" && p.back == "" && len(panes) > 0 {
		p.sidebarPane = panes[clamp(p.pane, len(panes))]
		if rawArt, err := json.Marshal(struct {
			Row list.Kept `json:"row"`
		}{Row: k.Artifact}); err == nil {
			p.sidebarHost.Resume(rawArt, s)
			if i, ok := p.sidebarHost.Current(); ok {
				p.artifact = i
			}
		}
	}
}

// goBack selects the pane that was selected before an update. The list of panes can be empty
// for a moment then, so the page tries until it has one.
func (p *Page) goBack(s page.Snapshot) {
	if p.back == "" {
		return
	}
	panes := p.workspacePanes(s)
	for i, pane := range panes {
		if pane.Record.ID == p.back {
			p.pane = i
		}
	}
	if len(panes) > 0 {
		p.back = ""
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
	if t, ok := s.(Tiling); ok {
		return t.PaneLayout()
	}
	return "grid"
}

// Tiling is an optional Snapshot capability: how to tile the terminals of a Workspace: grid,
// columns, stack or focus.
type Tiling interface{ PaneLayout() string }

// Facts puts the workspace's task in Extra["workspace"], and the selected pane in
// Extra["pane"], whichever part of the page has the focus.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	if nestedNavEnabled(s) {
		return p.nestedFacts(s)
	}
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
	f.Extra["pane"] = pane.Record.ID
	f.Extra["dockScope"] = p.dockScope(s)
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
		p.sidebarPane = pane
		arts := p.paneArtifacts(pane, s)
		sf := p.sidebarHost.Facts(s)
		f.Cursor = page.Cursor{
			At: p.artifact, Size: len(arts), Chrome: 10, RowHeight: 1,
			ViewTop: sf.Cursor.ViewTop, ViewBottom: sf.Cursor.ViewBottom, HasViewport: true,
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
	p.follow(s)
	defer p.note(s)
	if nestedNavEnabled(s) {
		return p.nestedDo(in, s)
	}
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		if p.sidebar && len(p.workspacePanes(s)) > 0 {
			p.artifact = in.Index
			p.syncSidebar(s)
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
			p.sideDockOverride, p.sideDockFocus = -1, false
			return []page.Effect{page.Status{Text: "Agents dock hidden (press D to show)"}}
		}
		p.sideDockOverride = 1
		return []page.Effect{page.Status{Text: "Agents dock shown (press D to hide)"}}
	case "toggle_side_dock_scope":
		p.sideDockIdx = 0
		if p.dockScope(s) == dockScopeAll {
			p.sideDockScope = dockScopeChildren
			p.sideDockFocus = p.sideDockFocus && len(p.activeSideDockPanes(s)) > 0
			return []page.Effect{page.Status{Text: "Agents dock -> Side panes only (alt+d switches · D hides)"}}
		}
		p.sideDockScope = dockScopeAll
		return []page.Effect{page.Status{Text: "Agents dock -> All active panes (alt+d switches · D hides)"}}
	case "toggle_noise_free":
		panes := p.workspacePanes(s)
		if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
			return nil
		}
		cur := panes[clamp(p.pane, len(panes))]
		if p.toggleNoiseFree(cur.Record.ID, s) {
			return []page.Effect{page.Status{Text: "Noise-Free view on (enter attach · N terminal · J/K scroll · g , settings)"}}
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
			return []page.Effect{page.Status{Text: "Focus -> Agents Dock"}}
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
				p.syncSidebar(s)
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
		p.stay = rec.ID
		p.pinStage(rec.ID, s)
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
	p.scrolloff = size.Scrolloff
	p.settleNoiseFreeScroll(size.W, size.H, s)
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
	p.syncSidebar(s)
}

func (p *Page) syncSidebar(s page.Snapshot) {
	if nestedNavEnabled(s) {
		p.syncNestedSidebar(s)
		return
	}
	_, side, ok := p.split(p.lastW, p.lastH)
	if !ok || side == 0 {
		return
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		return
	}
	p.sidebarPane = panes[clamp(p.pane, len(panes))]
	p.sidebarH = p.lastH - 1
	p.sidebarHost.Do(page.Settle{W: side, H: p.sidebarH, Scrolloff: p.scrolloff}, s)
	p.sidebarHost.Do(page.Select{Index: p.artifact}, s)
}

func clamp(i, n int) int { return max(0, min(i, n-1)) }
