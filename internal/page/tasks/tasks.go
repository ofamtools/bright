// Package tasks is the Tasks outliner, Task Hub, and Tasks modal. The full page and modal
// share the outliner cursor and inline editor so edits stay in sync across both surfaces.
package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/textedit"
)

// Page is one view of Tasks: either the full Tasks + Hub page, or the Tasks modal.
type Page struct {
	b               *board
	modal           bool
	oScroll         outlineScroll
	view            int
	todayOnly       bool
	todayDate       string
	index           hubMemo
	hubFocus        bool
	paneFilterFocus bool // directional container focus on Tasks > Threads 'Panes' dropdown
	dockFocus       bool // focus on bottom Active Panes dock (ctrl+w j/k)
	dockCollapsed   bool
	dockIdx         int
	dockScroll      int
	dockPrevHub     bool
	hubTab          int
	hubIdx          int
	hubAt           domain.Ref // the record of row hubIdx, which the focus follows
	hubSearch       *searchbox.Box
	hubRect         render.Rect     // last settled Hub rect, for viewport range queries
	hubExpandedSec  [5]bool         // by hubSection group
	hubExpandedKind map[string]bool // by artifact/question kind on Overview
	hubScrolls      map[string]int
	expanded        map[domain.Ref]bool
	composing       string
	hubBuf          *textedit.Buffer
	hubDrafts       map[string]string
	hubTargets      map[string]string
	threadPanes     map[string][]string // the panes a task's threads are narrowed to
	paneTurnIdx     map[string]int      // per-pane horizontal turn page offset (0 = newest)
	artifactNoun    map[string]string   // the noun a task's artifacts are narrowed to
	laneGrouping    string              // session override for Tasks > Lanes grouping (wave|feature|both|tree)
	laneTagFilter   map[string]string   // per-task active tag filter on Tasks > Lanes
	pendingTagView  string              // newly created custom tag view title to select on scope.create
	pages           map[string]int
	jumping         string // the list whose page number is being typed
	jumpBuf         *textedit.Buffer
	hubHistory      []string
	hubHistoryIdx   int
	hubScratch      string
	sentTaskID      string
	sentText        string
}

// Specs returns the full Tasks page and the Tasks modal, sharing one outliner board.
func Specs() (full, modal page.Spec) {
	b := newBoard()
	full = page.Spec{
		New: func() page.Page {
			return &Page{
				b:               b,
				hubExpandedKind: map[string]bool{},
				hubScrolls:      map[string]int{},
				expanded:        map[domain.Ref]bool{},
				hubSearch:       searchbox.New(),
				hubBuf:          textedit.New(""),
				hubDrafts:       map[string]string{},
				hubTargets:      map[string]string{},
				threadPanes:     map[string][]string{},
				paneTurnIdx:     map[string]int{},
				artifactNoun:    map[string]string{},
				laneTagFilter:   map[string]string{},
				pages:           map[string]int{},
				jumpBuf:         textedit.New(""),
			}
		},
		Keys: pageKeys(),
	}
	modal = page.Spec{
		New:  func() page.Page { return &Page{b: b, modal: true} },
		Keys: modalKeys(),
	}
	return full, modal
}

// Open clears Tasks page filters and selects a task by ID.
func Open(taskID string) page.Intent { return page.Command{Name: "open_task", Arg: taskID} }

// SelectTask moves the outliner cursor to idx regardless of hub focus.
func SelectTask(idx int) page.Intent { return page.Command{Name: "select_task", N: idx} }

// Indent indents or outdents the focused or currently edited task in place.
func Indent(outdent bool) page.Intent {
	if outdent {
		return page.Command{Name: "outdent"}
	}
	return page.Command{Name: "indent"}
}

// CloseModal commits any active inline task edit and closes the Tasks modal.
func CloseModal() page.Intent { return page.Command{Name: "close"} }

// HubAction dispatches a task.hub_* catalog action to the Tasks page.
func HubAction(actionID, arg string) page.Intent { return page.Command{Name: actionID, Arg: arg} }

// FocusHub focuses the Hub on the given tab index (0=overview..4=thread).
func FocusHub(tab int) page.Intent { return page.Command{Name: "focus_hub", N: tab} }

// SetToday enables the Today filter for date (empty clears it).
func SetToday(date string) page.Intent { return page.Command{Name: "set_today", Arg: date} }

// Fold collapses or expands a task's subtask tree (toggle, collapse, expand, collapse_all, expand_all).
func Fold(state, taskID string) page.Intent {
	if state == "" {
		state = "toggle"
	}
	return page.Command{Name: "fold:" + state, Arg: taskID}
}

func pageKeys() []page.Key {
	return []page.Key{
		// Normal mode: Hub focused
		{Name: "tab", Mode: "normal", When: "hubFocus", EndsCount: true, Intent: page.Command{Name: "hub_tab", N: 1}},
		{Name: "backtab", Mode: "normal", When: "hubFocus", EndsCount: true, Intent: page.Command{Name: "hub_tab", N: -1}},
		{Name: "enter", Mode: "normal", When: "hubFocus", Intent: page.Command{Name: "hub_activate"}},
		{Name: "space", Mode: "normal", When: "hubFocus && !paneFilterFocus", Intent: page.Command{Name: "hub_expand"}},
		{Name: "k", Mode: "normal", When: "hubFocus && threads && hubAtTop && !paneFilterFocus && containerFocus && !counting", Intent: page.Command{Name: "focus_pane_filter"}},
		{Name: "up", Mode: "normal", When: "hubFocus && threads && hubAtTop && !paneFilterFocus && containerFocus && !counting", Intent: page.Command{Name: "focus_pane_filter"}},
		{Name: "j", Mode: "normal", When: "hubFocus && paneFilterFocus", Intent: page.Command{Name: "leave_pane_filter"}},
		{Name: "down", Mode: "normal", When: "hubFocus && paneFilterFocus", Intent: page.Command{Name: "leave_pane_filter"}},
		{Name: "ctrl+r", Mode: "normal", When: "hubFocus && filtering", EndsCount: true, Intent: page.Search{Op: searchbox.OpCycleMode}},

		{Name: "P", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "bound", Arg: "record.toggle_pin"}},
		{Name: ">", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page", Arg: "next"}},
		{Name: "<", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page", Arg: "prev"}},
		{Name: "=", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page"}},
		{Name: "f", Mode: "normal", When: "threads && !dockFocus", Intent: page.Command{Name: "task.hub_filter_threads"}},
		{Name: "f", Mode: "normal", When: "artifacts && !dockFocus", Intent: page.Command{Name: "task.hub_filter_artifacts", Arg: "next"}},
		{Name: "F", Mode: "normal", When: "artifacts && !dockFocus", Intent: page.Command{Name: "task.hub_filter_artifacts", Arg: "prev"}},
		{Name: "v", Mode: "normal", When: "hubFocus && lanes && !dockFocus", Intent: page.Command{Name: "task.hub_cycle_lane_scope"}},
		{Name: "t", Mode: "normal", When: "hubFocus && lanes && !dockFocus", Intent: page.Command{Name: "task.hub_cycle_tag"}},

		// Normal mode: Active Panes dock focused
		{Name: "enter", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_activate"}},
		{Name: "v", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_open_live"}},
		{Name: "z", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},
		{Name: "c", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},
		{Name: "space", Mode: "normal", When: "dockFocus && dockCollapsed", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},

		// Normal mode: Outliner focused
		{Name: "i", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "i"}},
		{Name: "A", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "A"}},
		{Name: "enter", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "enter"}},
		{Name: "o", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "insert_below"}},
		{Name: "O", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "insert_above"}},
		{Name: "tab", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "normal", When: "!hubFocus && !dockFocus", EndsCount: true, Intent: page.Command{Name: "outdent"}},

		// Normal mode: Page-wide
		{Name: "Y", Mode: "normal", Intent: page.Command{Name: "toggle_today"}},
		{Name: "E", Mode: "normal", Intent: page.Command{Name: "toggle_expand"}},
		{Name: "-", Mode: "normal", When: "split", EndsCount: true, Intent: page.Command{Name: "drawer_shrink"}},
		{Name: "+", Mode: "normal", When: "split", EndsCount: true, Intent: page.Command{Name: "drawer_grow"}},

		// Insert mode: page number
		{Name: "esc", Mode: "insert", When: "jumping", Intent: page.Command{Name: "jump_stop"}},
		{Name: "enter", Mode: "insert", When: "jumping", Intent: page.Command{Name: "jump_go"}},

		// Insert mode: Hub composer
		{Name: "esc", Mode: "insert", When: "composing", Intent: page.Command{Name: "hub_stop"}},
		{Name: "enter", Mode: "insert", When: "composing && pasting", Intent: page.Command{Name: "hub_newline"}},
		{Name: "enter", Mode: "insert", When: "composing && !pasting", Intent: page.Command{Name: "hub_send"}},
		{Name: "ctrl+s", Mode: "insert", When: "composing && pasting", Intent: page.Command{Name: "hub_newline"}},
		{Name: "ctrl+s", Mode: "insert", When: "composing && !pasting", Intent: page.Command{Name: "hub_send"}},

		// Insert mode: Outliner inline task editing
		{Name: "esc", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "commit"}},
		{Name: "enter", Mode: "insert", When: "taskEditing && pasting", Intent: page.Command{Name: "edit_space"}},
		{Name: "enter", Mode: "insert", When: "taskEditing && !pasting", Intent: page.Command{Name: "commit_and_new"}},
		{Name: "tab", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "outdent"}},
	}
}

func modalKeys() []page.Key {
	return []page.Key{
		// Normal mode inside modal
		{Name: "esc", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "q", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "T", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "i", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "i"}},
		{Name: "A", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "A"}},
		{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "enter"}},
		{Name: "o", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "insert_below"}},
		{Name: "O", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "insert_above"}},
		{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "outdent"}},
		{Name: "e", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.set"}},
		{Name: "d", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.delete"}},
		{Name: "*", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.toggle_star"}},
		{Name: ";", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.actions.open"}},
		{Name: ":", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.palette.open"}},
		{Name: "!", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "pane.run_shell"}},
		{Name: "?", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.help.open"}},

		// Insert mode inside modal
		{Name: "esc", Mode: "insert", Intent: page.Command{Name: "commit"}},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: page.Command{Name: "edit_space"}},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: page.Command{Name: "commit_and_new"}},
		{Name: "tab", Mode: "insert", Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "insert", Intent: page.Command{Name: "outdent"}},
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	extra := map[string]string{}
	editing := p.b.isEditing()
	if editing {
		extra["taskEditing"] = "true"
		extra["editID"] = p.b.editingID()
		extra["editText"] = p.b.editText()
	}
	if p.modal {
		vis := p.visible(s)
		at := p.b.at(len(vis))
		extra["taskIdx"] = strconv.Itoa(at)
		extra["scroll"] = strconv.Itoa(p.oScroll.topLine())
		f := page.Facts{Editing: editing, Extra: extra}
		if editing {
			f.Caret, f.TextLen = p.b.editCaret()
		} else {
			vt, vb := p.oScroll.viewRange(len(vis))
			f.Cursor = page.Cursor{
				At: at, Size: len(vis), Chrome: 6, RowHeight: 1,
				ViewTop: vt, ViewBottom: vb, HasViewport: true,
			}
		}
		if len(vis) > 0 {
			f.Focused, f.HasFocused = vis[at], true
		}
		return f
	}

	vis := p.visible(s)
	taskAt := p.b.at(len(vis))
	split := p.canSplit(s)
	dockFocused := p.dockFocused(s)
	hubFocused := p.hubFocus && !dockFocused && split
	extra["taskIdx"] = strconv.Itoa(taskAt)
	extra["scroll"] = strconv.Itoa(p.oScroll.topLine())
	if split {
		extra["split"] = "true"
		switch p.hubTab {
		case 1:
			extra["lanes"] = "true"
		case threadTab:
			extra["paged"], extra["threads"] = "true", "true"
		case artifactTab:
			extra["paged"], extra["artifacts"] = "true", "true"
		}
	}
	if dockFocused {
		extra["dockFocus"] = "true"
		if p.dockCollapsed {
			extra["dockCollapsed"] = "true"
		}
	}
	if hubFocused {
		extra["hubFocus"] = "true"
	}
	if p.composing != "" {
		extra["composing"] = "true"
		extra["editText"] = p.hubBuf.String()
	}
	if p.todayOnly {
		extra["todayDate"] = cmp.Or(p.todayDate, todayISO(s))
	}

	f := page.Facts{
		Editing: p.composing != "" || p.jumping != "" || editing,
		Extra:   extra,
	}
	if p.jumping != "" {
		extra["jumping"] = "true"
		f.Caret, f.TextLen = p.jumpBuf.Cursor(), p.jumpBuf.Len()
	} else if p.composing != "" {
		f.Caret, f.TextLen = p.hubBuf.Cursor(), p.hubBuf.Len()
	} else if editing {
		f.Caret, f.TextLen = p.b.editCaret()
	}

	if dockFocused {
		rows := p.activePaneRows(s)
		at := clamp(p.dockIdx, len(rows))
		_, mh, _ := s.MainSize()
		visH := max(1, p.activePanesDockHeight(max(1, mh-1), s)-1)
		vt := clamp(p.dockScroll, max(1, len(rows)))
		vb := min(max(0, len(rows)-1), vt+visH-1)
		f.Cursor = page.Cursor{
			At: at, Size: len(rows), Chrome: 2, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		if len(rows) > 0 {
			f.Focused, f.HasFocused = rows[at].pane, true
		}
		return f
	}

	if hubFocused {
		paneFilterOn := p.paneFilterFocus && p.canFocusPaneFilter(s)
		f.Insets = !paneFilterOn
		if p.hubSearch != nil {
			f.Search = p.hubSearch.Facts()
			tkind := p.hubFilterTargetKind()
			mode := p.hubSearch.ActiveMode(s, tkind)
			extra["filterTargetKind"] = tkind
			extra["filterMode"] = mode.ID
			extra["filterModeLabel"] = mode.Name
			if strings.TrimSpace(p.hubSearch.Text()) != "" {
				extra["filtering"] = "true"
				extra["hubFiltering"] = "true"
			}
		}
		if paneFilterOn {
			extra["paneFilterFocus"] = "true"
			extra["hubRegion"] = "pane_filter"
		}
		if p.canFocusPaneFilter(s) {
			extra["containerFocus"] = "true"
		}
		if len(vis) > 0 {
			tk := vis[taskAt]
			extra["task"] = tk.ID
			groups := p.index.of(s)[tk.ID]
			sections := p.sections(tk.ID, groups, s)
			rows := sectionRows(sections)
			hubAt := clamp(p.hubIdx, len(rows))
			if hubAt == 0 {
				extra["hubAtTop"] = "true"
			}
			if sec, _, ok := sectionAtWithStart(sections, hubAt); ok && sec.hasPager {
				extra["paged"] = "true"
			}
			var vt, vb int
			if p.useGroupedLanesHub(s) {
				vt, vb = p.lanesHubViewRange(tk, groups, len(rows), s)
			} else {
				vt, vb = p.hubViewRange(tk, groups, len(rows), s)
			}
			f.Cursor = page.Cursor{
				At: hubAt, Size: len(rows), Chrome: 8, RowHeight: 1,
				ViewTop: vt, ViewBottom: vb, HasViewport: true,
			}
			f.Focused, f.HasFocused = tk, true
			if len(rows) > 0 && !paneFilterOn {
				f.Focused = rows[hubAt]
			}
		} else {
			extra["hubAtTop"] = "true"
			f.Cursor = page.Cursor{At: 0, Size: 0, Chrome: 8, RowHeight: 1, HasViewport: true}
		}
		return f
	}

	vt, vb := p.oScroll.viewRange(len(vis))
	f.Cursor = page.Cursor{
		At: taskAt, Size: len(vis), Chrome: 4, RowHeight: 1,
		ViewTop: vt, ViewBottom: vb, HasViewport: true,
	}
	if len(vis) > 0 {
		f.Focused, f.HasFocused = vis[taskAt], true
		extra["task"] = vis[taskAt].ID
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		if !p.modal && p.dockFocused(s) {
			rows := p.activePaneRows(s)
			p.dockIdx = clamp(in.Index, len(rows))
			_, mh, _ := s.MainSize()
			p.settleDock(max(1, mh-1), s)
		} else if !p.modal && p.hubFocused(s) {
			p.paneFilterFocus = false
			tk, _ := p.hubTask(s)
			rows := p.hubRows(tk, s)
			p.focusHubRow(clamp(in.Index, len(rows)))
			p.followHubRow(rows, s)
		} else {
			p.selectOutline(in.Index, s)
		}
	case page.JumpRoot:
		p.paneFilterFocus = false
		p.jumpRoot(in.Delta, s)
	case page.Column:
		if !p.modal && p.dockFocused(s) {
			return nil
		}
		return p.stepHubColumn(in.Step, s)
	case page.Window:
		if in.Vertical {
			return p.stepDockVertical(in.Step, s)
		}
		if !p.modal && p.dockFocus {
			p.dockFocus = false
			if in.Step > 0 && p.canSplit(s) {
				p.hubFocus = true
				return []page.Effect{page.Status{Text: "Task Hub"}}
			}
			p.hubFocus = false
			return []page.Effect{page.Status{Text: "Tasks tree"}}
		}
		if in.Step < 0 {
			return p.leaveHubToTree(s)
		}
		return p.stepHubDirection(in.Step, s)
	case page.Click:
		return p.click(in, s)
	case page.Search:
		return p.searchHub(in, s)
	case page.Show:
		p.show(in.Record, s)
	case page.Type:
		return p.typeRune(in.Rune)
	case page.Edit:
		return p.editOp(in.Op, s)
	case page.Settle:
		return p.settle(in, s)
	case page.Created:
		return p.created(in.Record, s)
	case page.Finished:
		return p.finished(in, s)
	}
	return nil
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Ref().IsZero() {
		return
	}
	if rec.Kind == "task" {
		p.expandAncestors(rec.ID, p.baseTasks(s))
		p.b.selectByID(p.visible(s), rec.ID)
		return
	}
	if !p.modal && p.hubFocused(s) {
		if tk, ok := p.hubTask(s); ok {
			p.turnToRow(tk, rec, s)
			for i, row := range p.hubRows(tk, s) {
				if row.Ref() == rec.Ref() {
					p.focusHubRow(i)
					return
				}
			}
		}
	}
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	if strings.HasPrefix(c.Name, "task.hub_") {
		return p.hubAction(c.Name, c.Arg, s)
	}
	if taskID, ok := strings.CutPrefix(c.Name, "set_target:"); ok {
		p.hubTargets[taskID] = c.Arg
		return nil
	}
	if state, ok := strings.CutPrefix(c.Name, "fold:"); ok {
		return p.foldAction(state, c.Arg, s)
	}
	switch c.Name {
	case "esc":
		if !p.modal && p.dockFocus {
			p.dockFocus = false
			p.hubFocus = p.dockPrevHub && p.canSplit(s)
			return []page.Effect{page.Status{Text: "Left Active Panes dock"}}
		}
		if !p.modal && p.hubFocused(s) {
			if strings.TrimSpace(p.hubSearchText()) != "" {
				p.searchHub(page.Search{Op: "clear"}, s)
				return []page.Effect{page.Status{Text: "Cleared filter"}}
			}
			if p.paneFilterFocus {
				p.paneFilterFocus = false
				return []page.Effect{page.Status{Text: "Left Panes selector"}}
			}
			p.hubFocus = false
		}
	case "dock_activate":
		return p.dockActivate(s)
	case "dock_open_live":
		return p.dockOpenLive(s)
	case "dock_toggle_collapse":
		return p.dockToggleCollapse(s)
	case "focus_pane_filter":
		if p.canFocusPaneFilter(s) {
			p.hubFocus = true
			p.paneFilterFocus = true
			return []page.Effect{page.Status{Text: "Panes selector · enter choose · l/j threads · h tasks · esc leave"}}
		}
	case "leave_pane_filter":
		if p.paneFilterFocus {
			p.paneFilterFocus = false
			return []page.Effect{page.Status{Text: "Threads cards · h/k panes · enter/space expand"}}
		}
	case "close":
		effects := p.b.commitEditWithTrim(p.visible(s), true)
		return append(effects, page.Close{})
	case "open_task":
		p.todayOnly = false
		p.view = 0
		p.expandAncestors(c.Arg, allTasks(s))
		p.b.selectByID(p.visible(s), c.Arg)
	case "select_task":
		p.b.setRawIdx(c.N)
	case "focus_hub":
		p.hubFocus = true
		p.paneFilterFocus = false
		p.hubTab = c.N
		p.focusHubRow(0)
	case "set_today":
		p.todayOnly = c.Arg != ""
		p.todayDate = c.Arg
	case "hub_tab":
		p.hubTab = cycle(p.hubTab, c.N, len(taskTabs))
		p.paneFilterFocus = false
		p.focusHubRow(0)
	case "hub_activate":
		return p.activateHubRow(s)
	case "hub_expand":
		return p.expandHubRow(s)
	case "toggle_today":
		p.todayOnly = !p.todayOnly
		p.b.setRawIdx(0)
		p.oScroll.reset()
		if p.todayOnly {
			return []page.Effect{page.Status{Text: "Tasks filtered to Today (" + cmp.Or(p.todayDate, todayISO(s)) + ")"}}
		}
		return []page.Effect{page.Status{Text: "Tasks Today filter cleared"}}
	case "toggle_expand":
		if tk, ok := p.hubTask(s); ok {
			return p.toggleHubSectionExpand(tk, s)
		}
	case "drawer_shrink", "drawer_grow":
		delta := -5
		if c.Name == "drawer_grow" {
			delta = 5
		}
		step := delta * max(1, c.N)
		next := clampTasksDrawerPct(tasksDrawerWidthPct(s) + step)
		return []page.Effect{
			page.Patch{
				Ref:    domain.Ref{Kind: "setting", ID: "ui.tasks_drawer_width_pct"},
				Props:  map[string]any{"value": next},
				Status: true,
			},
			page.Status{Text: fmt.Sprintf("Tasks drawer width: %d%% (-/+ resize)", next)},
		}
	case "edit":
		return p.startEdit(c.Arg, s)
	case "insert_below":
		return p.insertRelative(false, s)
	case "insert_above":
		return p.insertRelative(true, s)
	case "commit":
		return p.b.commitEditWithTrim(p.visible(s), true)
	case "edit_space":
		p.b.insertSpace()
	case "commit_and_new":
		if !tasksKeepSpacersEnabled(s) && p.b.isEmptyCreated() {
			return p.b.commitEditWithTrim(p.visible(s), true)
		}
		effects := p.b.commitEdit()
		for i, ef := range effects {
			if pt, ok := ef.(page.Patch); ok {
				pt.Action = "commit_and_new"
				effects[i] = pt
				return effects
			}
		}
		return append(effects, p.insertRelative(false, s)...)
	case "indent":
		return p.indentInPlace(false, s)
	case "outdent":
		return p.indentInPlace(true, s)
	case "hub_stop":
		return p.stopHubInput()
	case "jump_stop":
		return p.stopJump()
	case "jump_go":
		return p.sendJump(s)
	case "hub_newline":
		p.hubBuf.InsertText("\n")
	case "hub_send":
		return p.sendHubPrompt()
	case "bound":
		return []page.Effect{page.Bound{Action: c.Arg}}
	}
	return nil
}

func (p *Page) typeRune(r rune) []page.Effect {
	if p.jumping != "" {
		if r >= '0' && r <= '9' {
			p.jumpBuf.TypeRune(r)
		}
		return nil
	}
	if !p.modal && p.composing != "" {
		p.hubBuf.TypeRune(r)
		p.hubHistoryIdx = len(p.hubHistory)
		return nil
	}
	if p.b.isEditing() {
		p.b.typeRune(r)
	}
	return nil
}

func (p *Page) editOp(op string, s page.Snapshot) []page.Effect {
	if p.jumping != "" {
		if op == "newline" {
			return nil
		}
		p.jumpBuf.ApplyReadline(op)
		return nil
	}
	if !p.modal && p.composing != "" {
		if op == "previous" {
			p.hubHistoryStep(-1)
			return nil
		}
		if op == "next" {
			p.hubHistoryStep(1)
			return nil
		}
		if p.hubBuf.ApplyReadline(op) {
			p.hubHistoryIdx = len(p.hubHistory)
		}
		return nil
	}
	if p.b.isEditing() {
		if op == "previous" || op == "next" {
			return nil
		}
		if op == "backspace" && p.b.emptyEdit() {
			return p.b.mergeBlank(p.visible(s))
		}
		p.b.applyReadline(op)
	}
	return nil
}

func (p *Page) startEdit(trigger string, s page.Snapshot) []page.Effect {
	visible := p.visible(s)
	if len(visible) == 0 {
		return p.insertRelative(false, s)
	}
	return p.b.startEdit(visible[p.b.at(len(visible))], trigger)
}

func (p *Page) indentInPlace(outdent bool, s page.Snapshot) []page.Effect {
	var effects []page.Effect
	targetID := ""
	if p.b.isEditing() && p.b.editingID() != "" {
		targetID = p.b.editingID()
		effects = p.b.saveText()
	} else if f := p.Facts(s); f.HasFocused && f.Focused.Kind == "task" {
		targetID = f.Focused.ID
	}
	if targetID == "" {
		return nil
	}
	act := "task.indent"
	if outdent {
		act = "task.outdent"
	}
	p.b.setPendingFocus(targetID)
	return append(effects, page.Run{Action: act, Args: map[string]any{"id": targetID}})
}

func (p *Page) insertRelative(above bool, s page.Snapshot) []page.Effect {
	visible := p.visible(s)
	parentID := ""
	level := 1
	anchorID := ""
	if len(visible) > 0 {
		cur := visible[p.b.at(len(visible))]
		anchorID = cur.ID
		parentID = cur.StringProp("parentId")
		level = max(1, cur.IntProp("level"))
	}
	td := ""
	if !p.modal && p.todayOnly {
		td = cmp.Or(p.todayDate, todayISO(s))
	}
	p.b.setPendingAbove(above)
	return []page.Effect{page.InsertTask{
		ParentID:  parentID,
		AnchorID:  anchorID,
		TodayDate: td,
		Level:     level,
		Above:     above,
	}}
}

func (p *Page) created(rec domain.Record, s page.Snapshot) []page.Effect {
	if !p.modal && p.view >= 2 {
		p.view = 0
	}
	p.b.startCreated(rec)
	p.expandAncestors(rec.ID, p.baseTasks(s))
	p.b.selectCreated(p.visible(s), rec.ID)
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) finished(in page.Finished, s page.Snapshot) []page.Effect {
	switch in.Action {
	case "commit_and_new":
		return p.insertRelative(false, s)
	case "task.indent", "task.outdent":
		p.expandAncestors(p.b.pendingFocus(), p.baseTasks(s))
		p.b.applyPendingFocus(p.visible(s))
	case "scope.create":
		if in.Err == nil && p.pendingTagView != "" {
			p.selectPendingTagView(s)
		} else {
			p.pendingTagView = ""
		}
	case "task.send_prompt":
		if in.Err == nil && p.sentTaskID != "" {
			delete(p.hubDrafts, p.sentTaskID)
			p.hubBuf.Clear()
			p.hubHistory = append(p.hubHistory, p.sentText)
			if p.hubTab != 0 {
				p.hubTab = 4
			}
			if tk, ok := p.hubTask(s); ok {
				p.focusHubRow(max(0, len(p.hubRows(tk, s))-1))
			}
		}
		p.sentTaskID, p.sentText = "", ""
	}
	return nil
}

func (p *Page) settle(in page.Settle, s page.Snapshot) []page.Effect {
	p.oScroll.setScrolloff(in.Scrolloff)
	if p.modal {
		p.settleModal(in.W, in.H, s)
		return nil
	}
	return p.settleFull(in.W, in.H, in.Covered, s)
}

func stickyCallbacks(tasks []domain.Record, spans []outlineSpan, fv taskFoldView, curIdx, avail int, enabled bool) (reserve, pinned func(top int) int) {
	if !enabled {
		return nil, nil
	}
	reserve = func(top int) int {
		return stickyReserveCount(tasks, spans, fv, curIdx, top, avail)
	}
	pinned = func(top int) int {
		return len(computeStickyAncestors(tasks, spans, fv, curIdx, top, avail))
	}
	return reserve, pinned
}

func (p *Page) baseTasks(s page.Snapshot) []domain.Record {
	all := allTasks(s)
	immuneID := ""
	if p.b.isEditing() {
		immuneID = p.b.editingID()
	}
	// Insert-mode filter immunity: while editing/creating a task under an active left-tree
	// filter, keep the edited task and its entire ancestor chain visible until insert exits.
	if immuneID != "" && strings.TrimSpace(s.Search()) != "" {
		tree := s.TaskTree()
		if len(tree) == 0 {
			tree = all
		}
		all = domain.FilterRecordsWithImmunity(
			tree,
			tasksLeftMatcher(s),
			"title",
			"parentId",
			domain.FilterImmunity{Editing: true, ActiveID: immuneID},
		)
	}
	all = filterTasksByScope(all, s, immuneID)
	if p.modal {
		return all
	}
	base := all
	if p.view != 0 {
		views := allTaskViews(base, p.index.of(s), s)
		if idx := p.activeViewIndex(views); idx != 0 {
			base = views[idx].tasks
		}
	}
	if p.todayOnly {
		date := cmp.Or(p.todayDate, todayISO(s))
		return domain.TasksOnDate(all, base, date)
	}
	return base
}

func (p *Page) visible(s page.Snapshot) []domain.Record {
	return p.foldView(s).rows()
}

const (
	defaultTasksDrawerPct = 42
	minTasksDrawerPct     = 25
	maxTasksDrawerPct     = 70
)

func clampTasksDrawerPct(pct int) int {
	return max(minTasksDrawerPct, min(maxTasksDrawerPct, pct))
}

func tasksDrawerWidthPct(s page.Snapshot) int {
	if s == nil {
		return defaultTasksDrawerPct
	}
	raw := settingText(s, "ui.tasks_drawer_width_pct")
	if raw == "" {
		return defaultTasksDrawerPct
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultTasksDrawerPct
	}
	return clampTasksDrawerPct(n)
}

func tasksSplitWidth(w int, s page.Snapshot) int {
	pct := tasksDrawerWidthPct(s)
	left := w * pct / 100
	if pct >= defaultTasksDrawerPct {
		left = max(36, left)
	} else {
		left = max(24, left)
	}
	if maxLeft := w - 24; maxLeft > 0 && left > maxLeft {
		left = maxLeft
	}
	return max(1, left)
}

func allTasks(s page.Snapshot) []domain.Record { return slices.Collect(s.Records("task")) }
func todayISO(s page.Snapshot) string          { return s.Now().Local().Format(domain.DateISO) }
func clamp(i, n int) int                       { return max(0, min(i, n-1)) }
func cycle(index, step, n int) int             { return ((index+step)%n + n) % n }

func (p *Page) settleFull(w, h int, modalOpen bool, s page.Snapshot) []page.Effect {
	idx := p.index.of(s)
	base := p.baseTasks(s)
	if modalOpen {
		base = allTasks(s)
	}
	fv := p.foldViewFor(base, s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.b.at(len(tasks))
	p.b.selectAt(curIdx, len(tasks))
	split := p.canSplit(s)
	if !split {
		p.hubFocus = false
		p.paneFilterFocus = false
	}
	if !p.canFocusPaneFilter(s) {
		p.paneFilterFocus = false
	}
	var effects []page.Effect
	if p.composing != "" && (!split || len(tasks) == 0 || tasks[curIdx].ID != p.composing) {
		effects = append(effects, p.stopHubInput()...)
	}
	if p.jumping != "" && (!split || len(tasks) == 0 || p.pageKey(tasks[curIdx].ID) != p.jumping) {
		effects = append(effects, p.stopJump()...)
	}
	bodyAvail := max(1, h-1)
	p.settleDock(bodyAvail, s)
	dockH := p.activePanesDockHeight(bodyAvail, s)
	bodyH := max(1, bodyAvail-dockH)
	outlineW := w
	if split {
		left := tasksSplitWidth(w, s)
		outlineW = left
		right := render.Rect{X: left, Y: 1, W: w - left, H: bodyH}
		p.hubRect = right
		if len(tasks) > 0 {
			if p.useGroupedLanesHub(s) {
				p.settleLanesHub(right, tasks[curIdx], idx[tasks[curIdx].ID], s)
			} else {
				p.settleHub(right, tasks[curIdx], idx[tasks[curIdx].ID], s)
			}
		}
	}
	if len(tasks) == 0 {
		p.oScroll.reset()
		return effects
	}
	outlineRect := render.Rect{W: outlineW, H: bodyH}
	spans, total, caretRow := p.measureOutline(outlineRect, tasks, curIdx, idx, fv, folding, split, modalOpen, s)
	cur := tasks[curIdx]
	editing := p.b.editingTask(cur.ID) && !modalOpen
	reserve, pinned := stickyCallbacks(tasks, spans, fv, curIdx, bodyH, tasksStickyAncestors(s) && !modalOpen)
	p.oScroll.settle(spans, total, curIdx, cur.ID, bodyH, outlineW, editing, caretRow, reserve, pinned)
	return effects
}

func (p *Page) selectOutline(target int, s page.Snapshot) {
	if p.modal {
		p.selectModalOutline(target, s)
		return
	}
	p.selectFullOutline(target, s)
}

func (p *Page) selectFullOutline(target int, s page.Snapshot) {
	idx := p.index.of(s)
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	split := p.canSplit(s)
	outlineW, bodyH, ok := p.oScroll.lastSize()
	if !ok {
		mw, mh, _ := s.MainSize()
		outlineW = mw
		if split {
			outlineW = tasksSplitWidth(mw, s)
		}
		bodyAvail := max(1, mh-1)
		bodyH = max(1, bodyAvail-p.activePanesDockHeight(bodyAvail, s))
	}
	if outlineW > 0 && bodyH > 0 {
		outlineRect := render.Rect{W: outlineW, H: bodyH}
		spans, total, _ := p.measureOutline(outlineRect, tasks, curIdx, idx, fv, folding, split, false, s)
		if p.oScroll.trySubScroll(spans, total, curIdx, tasks[curIdx].ID, target, bodyH, outlineW) {
			return
		}
	}
	nextIdx := clamp(target, len(tasks))
	p.b.selectAt(nextIdx, len(tasks))
	if outlineW > 0 && bodyH > 0 {
		outlineRect := render.Rect{W: outlineW, H: bodyH}
		spans, total, caretRow := p.measureOutline(outlineRect, tasks, nextIdx, idx, fv, folding, split, false, s)
		cur := tasks[nextIdx]
		reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, bodyH, tasksStickyAncestors(s))
		p.oScroll.settle(spans, total, nextIdx, cur.ID, bodyH, outlineW, p.b.editingTask(cur.ID), caretRow, reserve, pinned)
	}
}

func (p *Page) selectModalOutline(target int, s page.Snapshot) {
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	iw, listAvail, ok := p.oScroll.lastSize()
	if !ok {
		mw, mh, _ := s.MainSize()
		iw = max(12, mw-4)
		listAvail = max(1, mh-5)
	}
	if iw > 0 && listAvail > 0 {
		spans, total, _ := p.measureModal(iw, listAvail, tasks, curIdx, fv, folding, s)
		if p.oScroll.trySubScroll(spans, total, curIdx, tasks[curIdx].ID, target, listAvail, iw) {
			return
		}
	}
	nextIdx := clamp(target, len(tasks))
	p.b.selectAt(nextIdx, len(tasks))
	if iw > 0 && listAvail > 0 {
		spans, total, caretRow := p.measureModal(iw, listAvail, tasks, nextIdx, fv, folding, s)
		cur := tasks[nextIdx]
		reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, listAvail, tasksStickyAncestors(s))
		p.oScroll.settle(spans, total, nextIdx, cur.ID, listAvail, iw, p.b.editingTask(cur.ID), caretRow, reserve, pinned)
	}
}
