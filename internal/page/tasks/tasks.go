// Package tasks is the Tasks outliner, Task Hub, and Tasks modal. The full page and modal
// share the outliner cursor and inline editor so edits stay in sync across both surfaces.
package tasks

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
)

// Page is one view of Tasks: either the full Tasks + Hub page, or the Tasks modal.
type Page struct {
	b               *board
	modal           bool
	activeListID    string
	listIndex       int
	listsFocus      bool
	modalScoped     bool
	oScroll         outlineScroll
	view            int
	todayOnly       bool
	todayDate       string
	todayView       string
	area            render.Rect // the size of the last layout
	index           hubMemo
	pending         <-chan *Page
	requested       taskSource
	published       taskSource
	pendingActive   uint64
	pendingReveal   page.Intent
	days            dayMemo
	hubFocus        bool
	revealedID      string // the task that enter went to: listed whatever the filter
	paneFilterFocus bool   // directional container focus on Tasks > Threads 'Panes' dropdown
	dockFocus       bool   // focus on bottom Active Panes dock (ctrl+w j/k)
	dockCollapsed   bool
	dockIdx         int
	dockScroll      int
	dockPrevHub     bool
	drawerOpen      bool   // lanes layout: the hub drawer is open, for this session
	drawerTask      string // the task whose body drawerTop scrolls
	drawerTop       int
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
	turnsBefore     map[string]int      // paneTurnIdx from before the hub was searched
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
	active          activeView // what the Active view shows
	notesExpanded   map[string]bool
	gradient        gradientAnim
	screens         screens // the root tasks, or one of them with its tree
	forest          taskForest
	sheets          map[string]*sheet // the views that the page draws with

	sidebar        projection[taskStamp, []lists.Entry]
	coveredSettle  projection[outlineStamp, taskFoldView]
	coveredDraw    projection[outlineStamp, taskFoldView]
	folded         projection[outlineStamp, taskFoldView]
	headings       projection[outlineStamp, taskHeading]
	layouts        [2]projection[layoutStamp, outline]
	hubSections    projection[hubStamp, []hubSection]
	threadPages    projection[hubStamp, threadPage]
	activeKey      activeStamp
	activeRevision uint64
	notesRevision  uint64
	filters        hubFilters
}

// Specs returns the full Tasks page and the Tasks modal, sharing one outliner board.
func Specs() (full, modal page.Spec) {
	b := newBoard()
	full = page.Spec{
		New: func() page.Page {
			p := &Page{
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
				notesExpanded:   map[string]bool{},
				sheets:          newSheets(),
			}
			return p
		},
		Keys:   lists.PageKeys(),
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "hub_tab"), cycles.Naming(cycles.View, "task.hub_cycle_view")),
	}
	modal = page.Spec{
		New: func() page.Page {
			return &Page{b: b, modal: true, notesExpanded: map[string]bool{}, sheets: newSheets()}
		},
		Keys: lists.ModalKeys(),
	}
	return full, modal
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	if p.cold() {
		return page.Facts{ModeFor: "*", MarksMatches: true}
	}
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
		extra["tasksModal"] = "true"
		extra["taskIdx"] = strconv.Itoa(at)
		extra["scroll"] = strconv.Itoa(p.oScroll.topLine())
		if p.modalScoped && p.activeListID != "" {
			extra["checklistId"] = p.activeListID
			extra["checklistModal"] = "true"
		} else if modalChecklistMode(s) {
			extra["checklistId"] = p.selectedListID()
		}
		if p.listsFocused(s) && !editing {
			return p.listsFacts(s, extra)
		}
		f := page.Facts{Editing: editing, ModeFor: "*", MarksMatches: true, Extra: extra}
		if p.usesChecklistItems(p.selectedListID(), s) {
			f.NewKind = "checklist_item"
		}
		if p.modalScoped {
			f.ModeFor = ""
		}
		if editing {
			f.Caret, f.TextLen = p.b.editCaret()
			f.EditText = p.b.editText()
		} else {
			extra["treeActive"] = "true"
			f.MinorModes = append(f.MinorModes, "minor.trait.tree")
			vt, vb := p.oScroll.viewRange(len(vis))
			f.Cursor = page.Cursor{
				At: at, Size: len(vis), Chrome: 6, RowHeight: 1,
				ViewTop: vt, ViewBottom: vb, HasViewport: true,
			}
		}
		if len(vis) > 0 {
			f.Focused, f.HasFocused = vis[at], true
		}
		p.addTasksGuards(&f, extra)
		return f
	}

	vis := p.visible(s)
	taskAt := p.at(len(vis))
	if opened := p.openedTask(s); opened != "" {
		extra["taskList"], extra["openTask"] = "one", opened
	} else if p.twoScreens(s) {
		extra["taskList"] = "roots"
	}
	split := p.canSplit(s)
	dockFocused := p.dockFocused(s)
	hubFocused := p.hubFocus && !dockFocused && split
	extra["taskIdx"] = strconv.Itoa(taskAt)
	extra["scroll"] = strconv.Itoa(p.oScroll.topLine())
	extra["checklistId"] = p.selectedListID()
	if p.listsFocused(s) && !editing && p.composing == "" && p.jumping == "" {
		return p.listsFacts(s, extra)
	}
	if p.lanesLayout(s) {
		extra["lanesLayout"] = "true"
		if p.drawerOpen {
			extra["drawer"] = "open"
		}
	}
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
		extra["todayOnly"] = "true"
		extra["todayDate"] = cmp.Or(p.todayDate, todayISO(s))
		extra["todayView"] = p.activeTodayView(s)
	}

	f := page.Facts{
		Editing:      p.composing != "" || p.jumping != "" || editing,
		ModeFor:      "*", // the shared search, over the outline
		MarksMatches: true,
		Extra:        extra,
	}
	if p.jumping != "" {
		extra["jumping"] = "true"
		f.Caret, f.TextLen = p.jumpBuf.Cursor(), p.jumpBuf.Len()
		f.EditText = p.jumpBuf.String()
	} else if p.composing != "" {
		f.Caret, f.TextLen = p.hubBuf.Cursor(), p.hubBuf.Len()
		f.EditText = p.hubBuf.String()
	} else if editing {
		f.Caret, f.TextLen = p.b.editCaret()
		f.EditText = p.b.editText()
	}

	if dockFocused {
		rows := p.activePaneRows(s)
		at := clamp(p.dockIdx, len(rows))
		inSight := p.dockRowsInSight(rows, p.mainBody(s).H, s)
		vt := clamp(p.dockScroll, max(1, len(rows)))
		vb := min(max(0, len(rows)-1), vt+inSight-1)
		f.Cursor = page.Cursor{
			At: at, Size: len(rows), Chrome: 2, RowHeight: dockRowHeight(rows, s),
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		if len(rows) > 0 {
			f.Focused, f.HasFocused = rows[at].pane, true
		}
		p.addTasksGuards(&f, extra)
		return f
	}

	if hubFocused {
		paneFilterOn := p.paneFilterFocus && p.canFocusPaneFilter(s)
		f.Insets = !paneFilterOn
		if p.hubSearch != nil {
			tkind := p.hubFilterTargetKind()
			f.Search, f.ModeFor = p.hubSearch.Facts(), cmp.Or(tkind, "*")
			mode := searchbox.Mode(s, tkind)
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
			at, bodySteps := p.drawerCursor(tk, hubAt, s)
			if at == 0 {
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
				At: at, Size: len(rows) + bodySteps, Chrome: 8, RowHeight: 1,
				ViewTop: min(at, vt+bodySteps), ViewBottom: vb + bodySteps, HasViewport: true,
			}
			if bodySteps > 0 && len(rows) == 0 {
				f.Cursor.Size = bodySteps + 1
			}
			f.Focused, f.HasFocused = tk, true
			if len(rows) > 0 && !paneFilterOn {
				f.Focused = rows[hubAt]
				f.View = p.viewOf(f.Focused, s)
				if p.onThreadCard(f.Focused, s) {
					extra["onCard"] = "true"
				}
			}
		} else {
			extra["hubAtTop"] = "true"
			f.Cursor = page.Cursor{At: 0, Size: 0, Chrome: 8, RowHeight: 1, HasViewport: true}
		}
		p.addTasksGuards(&f, extra)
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
		f.View = p.viewOf(vis[taskAt], s)
	}
	f.Guards = p.listGuards(f.Focused, s)
	p.addTasksGuards(&f, extra)
	return f
}

func (p *Page) addTasksGuards(f *page.Facts, extra map[string]string) {
	for _, k := range []string{"hubFocus", "dockFocus", "listsFocus", "lanesLayout", "jumping", "composing", "taskEditing", "tasksModal", "checklistModal", "treeActive"} {
		if v := extra[k]; v != "" {
			if f.Guards == nil {
				f.Guards = map[string]string{}
			}
			f.Guards[k] = v
		}
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if settle, ok := in.(page.Settle); ok {
		p.project(settle, s)
		if p.cold() {
			return nil
		}
	} else {
		p.pendingReveal = nil
		if projectionHost(s) != nil {
			switch in.(type) {
			case page.Show, page.Reveal:
				p.forest = taskForest{}
				if p.published == (taskSource{}) || p.pending != nil {
					p.pendingReveal = in
				}
			case page.Created:
				// Explicit navigation may name a newly inserted task.
				p.forest = taskForest{}
			}
		}
	}
	switch in.(type) {
	case page.Show, page.Reveal, page.Command, page.Select, page.Click:
		p.uncover(s)
	}
	if p.modal {
		p.b.lend()
	}
	effects := p.react(in, s)
	p.noteFocus(s)
	return effects
}

func (p *Page) react(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		p.revealedID = "" // the cursor moves on: the filters hold again
		if p.listsFocused(s) {
			p.selectListAt(in.Index, s)
		} else if !p.modal && p.dockFocused(s) {
			rows := p.activePaneRows(s)
			p.dockIdx = clamp(in.Index, len(rows))
			p.settleDock(p.mainBody(s).H, s)
		} else if !p.modal && p.hubFocused(s) {
			p.paneFilterFocus = false
			tk, _ := p.hubTask(s)
			rows := p.hubRows(tk, s)
			p.selectInDrawer(tk, in.Index, len(rows), s)
			p.followHubRow(rows, s)
		} else {
			p.selectOutline(in.Index, s)
			p.moveOffDone(s)
		}
	case page.Wheel:
		p.wheelPast(in.Delta, s)
	case page.JumpRoot:
		p.paneFilterFocus = false
		p.jumpRoot(in.Delta, s)
	case page.Column:
		if !p.modal && p.dockFocused(s) {
			return nil
		}
		if eff, handled := p.stepListsHorizontal(in.Step, s); handled {
			return eff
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
		if eff, handled := p.stepListsHorizontal(in.Step, s); handled {
			return eff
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
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Type:
		return p.typeRune(in.Rune)
	case page.Edit:
		return p.editOp(in.Op, s)
	case page.ReplaceText:
		return p.replaceText(in.Back, in.Text)
	case page.Settle:
		return p.settle(in, s)
	case page.Created:
		return p.created(in.Record, s)
	case page.Finished:
		return p.finished(in, s)
	case page.PaneReplied:
		p.onPaneReplied(in, s)
	}
	return nil
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Ref().IsZero() {
		if p.modal {
			p.modalScoped = false
			p.listsFocus = false
			if modalChecklistMode(s) {
				p.activeListID = p.defaultModalListID(s)
			} else {
				p.activeListID = ""
			}
		}
		if id := p.b.stoodOn(); p.modal && id != "" { // the page lists other rows: start on its task
			p.expandAncestors(id, p.baseTasks(s))
			p.b.selectByID(p.visible(s), id)
		}
		return
	}
	if rec.Kind == "checklist" {
		if p.modal {
			p.activeListID = rec.ID
			p.modalScoped = true
			p.listsFocus = false
		} else {
			p.selectListID(rec.ID)
			p.listsFocus = true
		}
		return
	}
	if rec.Kind == "task" || rec.Kind == "checklist_item" {
		if !p.modal || modalChecklistMode(s) {
			p.selectListID(itemChecklistID(rec))
			p.listsFocus = false
		}
		p.expandAncestors(rec.ID, p.baseTasks(s))
		p.bringHome(rec.ID, s)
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
	if eff, handled := p.listsCommand(c, s); handled {
		return eff
	}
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
		if !p.modal && p.listsFocused(s) {
			p.listsFocus = false
			return []page.Effect{page.Status{Text: "Tasks tree"}}
		}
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
			if p.lanesLayout(s) {
				p.closeDrawer()
				return []page.Effect{page.Status{Text: "Closed the task drawer"}}
			}
		} else if !p.modal && p.drawerOpen && p.lanesLayout(s) {
			p.closeDrawer()
			return []page.Effect{page.Status{Text: "Closed the task drawer"}}
		}
	case "drawer_enter":
		if len(p.visible(s)) == 0 { // nothing to show: enter starts the first task, as before
			return p.startEdit("enter", s)
		}
		return p.enterDrawer(s)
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
			return []page.Effect{page.Status{Text: page.JoinHints("Panes selector", paneFilterHints(s))}}
		}
	case "leave_pane_filter":
		if p.paneFilterFocus {
			p.paneFilterFocus = false
			return []page.Effect{page.Status{Text: threadCardsHints(s)}}
		}
	case "close":
		effects := p.b.commitEditWithTrim(p.visible(s), true)
		return append(effects, page.Close{})
	case "open_task":
		p.todayOnly = false
		p.todayView = ""
		p.view = 0
		p.expandAncestors(c.Arg, allTasks(s))
		p.bringHome(c.Arg, s)
		p.b.selectByID(p.visible(s), c.Arg)
	case "select_task":
		p.b.setRawIdx(c.N)
	case "return_to":
		p.returnTo(c.Arg, c.N, s)
	case "open_list":
		return p.openList(c.Arg, s)
	case "leave_list":
		return p.leaveList(s)
	case "focus_hub":
		p.openDrawer(s)
		p.hubFocus = true
		p.paneFilterFocus = false
		p.hubTab = c.N
		p.focusHubRow(0)
	case "set_today":
		p.todayOnly = c.Arg != ""
		p.todayDate = c.Arg
	case "hub_tab":
		p.openDrawer(s)
		p.hubTab = cycle(p.hubTab, c.N, len(taskTabs))
		p.paneFilterFocus = false
		p.focusHubRow(0)
	case "hub_activate":
		return p.activateHubRow(s)
	case "flip_card":
		if r := p.Facts(s).Focused; r.Kind == "turn" && r.ID == c.Arg {
			return p.toggleHubRow(r, s)
		}
		return []page.Effect{page.Status{Text: "Put the cursor on that thread first (g h t)"}}
	case "hub_expand":
		return p.expandHubRow(s)
	case "toggle_today":
		return p.toggleToday(s)
	case "toggle_notes":
		return p.toggleTaskNotes(c.Arg, s)
	case "toggle_expand":
		if tk, ok := p.hubTask(s); ok {
			return p.toggleHubSectionExpand(tk, s)
		}
	case "drawer_shrink", "drawer_grow":
		return p.resizeDrawer(c.Name == "drawer_grow", c.N, s)
	case "edit":
		if p.modal && p.listsFocused(s) {
			if c.Arg == "enter" {
				p.listsFocus = false
				return []page.Effect{page.Status{Text: "Tasks tree"}}
			}
			cl, hasCL := p.activeChecklistRecord(s)
			eff, _ := lists.RecordCommand("list_rename_prompt", "", cl, hasCL)
			return eff
		}
		return p.startEdit(c.Arg, s)
	case "insert_below":
		if p.modal && p.listsFocused(s) {
			cl, hasCL := p.activeChecklistRecord(s)
			eff, _ := lists.RecordCommand("list_new", "", cl, hasCL)
			return eff
		}
		return p.insertRelative(false, s)
	case "insert_above":
		if p.modal && p.listsFocused(s) {
			cl, hasCL := p.activeChecklistRecord(s)
			eff, _ := lists.RecordCommand("list_new", "", cl, hasCL)
			return eff
		}
		return p.insertRelative(true, s)
	case "commit":
		return p.b.commitEditWithTrim(p.visible(s), c.Arg != "keep")
	case "edit_space":
		p.b.insertSpace()
	case "commit_and_new":
		if p.b.isEmptyCreated() {
			if !tasksKeepSpacersEnabled(s) {
				return p.b.commitEditWithTrim(p.visible(s), true)
			}
			// Before the edit ends: a search shows the blank line only while it is edited.
			insert := p.insertRelative(false, s)
			return append(p.b.commitSpacer(), insert...)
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
		if p.modal && p.listsFocused(s) {
			p.listsFocus = false
			return []page.Effect{page.Status{Text: "Tasks tree"}}
		}
		return p.indentInPlace(false, s)
	case "outdent":
		return p.indentInPlace(true, s)
	case "task.move_up", "task.move_down", "task.move_top", "task.move_bottom", "task.move_done":
		return p.moveTaskAction(c.Name, c.N, s)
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

func (p *Page) replaceText(back int, text string) []page.Effect {
	if !p.modal && p.composing != "" {
		p.hubBuf.ReplaceBeforeCaret(back, text)
		p.hubHistoryIdx = len(p.hubHistory)
		return nil
	}
	if p.b.isEditing() {
		p.b.replaceBeforeCaret(back, text)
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
		p.hubBuf.SetVisualLines(readlineVisualLines(s))
		if p.hubBuf.ApplyReadline(op) {
			p.hubHistoryIdx = len(p.hubHistory)
		}
		return nil
	}
	if p.b.isEditing() {
		if op == "previous" || op == "next" {
			return nil
		}
		if op == "backspace" && p.b.atStart() {
			return p.b.mergeIntoAbove(p.visible(s))
		}
		p.b.setEditVisualLines(readlineVisualLines(s))
		p.b.applyReadline(op)
	}
	return nil
}

func (p *Page) startEdit(trigger string, s page.Snapshot) []page.Effect {
	visible := p.visible(s)
	if len(visible) == 0 {
		return p.insertRelative(false, s)
	}
	return p.b.startEdit(visible[p.at(len(visible))], trigger)
}

func (p *Page) insertRelative(above bool, s page.Snapshot) []page.Effect {
	fv := p.foldView(s)
	visible := fv.rows()
	parentID := ""
	level := 1
	anchorID := ""
	if opened := p.openedTask(s); opened != "" && len(visible) > 0 && visible[p.at(len(visible))].ID == opened {
		// From the heading a new task goes in as the first one of the opened task.
		parentID, level, above = opened, len(fv.ancestors(opened))+2, true
		if len(visible) > 1 {
			anchorID = visible[1].ID
		}
	} else if len(visible) > 0 {
		cur := visible[p.at(len(visible))]
		anchorID = cur.ID
		parentID = fv.parent(cur.ID)
		level = len(fv.ancestors(cur.ID)) + 1
	}
	td := ""
	if !p.modal && p.todayOnly && p.activeTodayView(s) == domain.TodayViewAssigned {
		td = cmp.Or(p.todayDate, todayISO(s))
	}
	p.b.setPendingAbove(above)
	if listID := p.selectedListID(); p.usesChecklistItems(listID, s) {
		return p.insertChecklistItem(listID, parentID, anchorID, level, above, s)
	}
	return []page.Effect{page.InsertTask{
		ParentID:  parentID,
		AnchorID:  anchorID,
		TodayDate: td,
		Level:     level,
		Above:     above,
	}}
}

func (p *Page) created(rec domain.Record, s page.Snapshot) []page.Effect {
	if rec.Kind == "checklist" {
		p.modalScoped = false
		p.selectListID(rec.ID)
		p.listsFocus = false
		return []page.Effect{page.Status{Text: "List created · " + lists.TitleOf(rec)}}
	}
	if !p.modal && p.view >= 2 {
		p.view = 0
	}
	p.b.startCreated(rec)
	p.holdCreated(rec)
	if sc, ok := page.ActiveScope(s); ok && !sc.IsEmpty() {
		p.b.holdForScope(sc.ID, rec.ID)
	}
	p.expandAncestors(rec.ID, p.baseTasks(s))
	p.bringOn(rec.ID, s)
	p.b.selectCreated(p.visible(s), rec.ID)
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) finished(in page.Finished, s page.Snapshot) []page.Effect {
	switch in.Action {
	case "commit_and_new":
		return p.insertRelative(false, s)
	case "task.indent", "task.outdent", "task.move_up", "task.move_down", "task.move_top", "task.move_bottom", "task.move":
		p.expandAncestors(p.b.pendingFocus(), p.baseTasks(s))
		p.bringOn(p.b.pendingFocus(), s)
		p.b.applyPendingFocus(p.visible(s))
	case "scope.create":
		if in.Err == nil && p.pendingTagView != "" {
			p.selectPendingTagView(s)
		} else {
			p.pendingTagView = ""
		}
	case "task.send_prompt":
		p.sentText = cmp.Or(in.Text, p.sentText)
		if in.Err != nil && p.sentTaskID != "" {
			p.hubDrafts[p.sentTaskID] = p.sentText
		}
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
	p.oScroll.setScroll(in.Scrolloff, page.ScrollsPastEnd(s))
	if p.modal {
		p.settleModal(in.W, in.H, s)
		return nil
	}
	return p.settleFull(in.W, in.H, in.Covered, s)
}

func (p *Page) baseTasks(s page.Snapshot) []domain.Record {
	if !p.modal && p.todayOnly {
		return p.withEdited(p.todayRows(s, cmp.Or(p.todayDate, todayISO(s))), s)
	}
	_, base := p.viewTasks(s)
	return p.withEdited(base, s)
}

// viewTasks is every task in scope, and those of the current view, without the Today filter.
func (p *Page) viewTasks(s page.Snapshot) (all, base []domain.Record) {
	all = p.listScopedAllTasks(s)
	if p.modal && p.modalScoped {
		return all, all
	}
	immuneID := p.revealedID
	if p.b.isEditing() {
		immuneID = p.b.editingID()
	}
	// Insert-mode filter immunity: while editing/creating a task under an active left-tree
	// filter, keep the edited task and its entire ancestor chain visible until insert exits.
	if immuneID != "" && strings.TrimSpace(s.Search()) != "" {
		tree := p.unfilteredListRecords(s)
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
	var scopeHeld map[string]bool
	if sc, ok := page.ActiveScope(s); ok && !sc.IsEmpty() {
		scopeHeld = p.b.scopeHeldSet(sc.ID)
	}
	all = filterTasksByScope(all, s, immuneID, scopeHeld)
	base = all
	if p.modal {
		return all, base
	}
	if p.view != 0 {
		views := allTaskViews(base, p.index.of(s), s, p.active.picker(s))
		if idx := p.activeViewIndex(views); idx != 0 {
			base = views[idx].tasks
		}
	}
	return all, base
}

func (p *Page) visible(s page.Snapshot) []domain.Record {
	return p.foldView(s).rows()
}

func allTasks(s page.Snapshot) []domain.Record { return slices.Collect(s.Records("task")) }
func todayISO(s page.Snapshot) string          { return s.Now().Local().Format(domain.DateISO) }
func clamp(i, n int) int                       { return max(0, min(i, n-1)) }
func cycle(index, step, n int) int             { return ((index+step)%n + n) % n }

func readlineVisualLines(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_visual_lines", true)
}
