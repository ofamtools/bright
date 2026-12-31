package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// With ui.tasks_list = "roots" the list of the Tasks page has two screens in the same place:
// the root tasks alone, and one opened root task with its whole tree under it. Both are task
// lists for the one renderer; what differs is which rows a taskFoldView holds.

const (
	settingTasksList = "ui.tasks_list"
	tasksListRoots   = "roots"
)

// screens is where the page stands between the two screens.
type screens struct {
	opened    string        // the root task whose tree is on screen; "" for the root tasks
	leftAt    int           // the row of the root tasks that the opened one was on
	leftView  outlineScroll // how the root tasks were scrolled then
	whole     string        // the search under which the opened task shows its whole tree
	showsDone string        // a done root task that something led to: listed until the cursor moves
	focusID   string        // the task that the cursor was on after the last key or frame,
	focusAt   int           // and its row
	covered   bool          // the Tasks modal is open, which moves the shared cursor
}

func (v *screens) openedID() string           { return v.opened }
func (v *screens) isCovered() bool            { return v.covered }
func (v *screens) focus() (id string, at int) { return v.focusID, v.focusAt }
func (v *screens) note(id string, at int)     { v.focusID, v.focusAt = id, at }
func (v *screens) cover(on bool)              { v.covered = on }
func (v *screens) showWhole(search string)    { v.whole = search }
func (v *screens) wholeUnder() string         { return v.whole }
func (v *screens) showDone(id string)         { v.showsDone = id }
func (v *screens) doneShown() string          { return v.showsDone }

// enter turns to the tree of a root task, and remembers where the root tasks were left.
func (v *screens) enter(id string, at int, view outlineScroll) {
	if v.opened == "" {
		v.leftAt, v.leftView = at, view
	}
	v.opened, v.whole = id, ""
}

// leave turns back to the root tasks. It says where they were left.
func (v *screens) leave() (at int, view outlineScroll) {
	at, view = v.leftAt, v.leftView
	v.opened, v.whole = "", ""
	return at, view
}

func (v *screens) keep() keptScreens {
	return keptScreens{Opened: v.opened, LeftAt: v.leftAt, LeftTop: v.leftView.topLine()}
}

func (v *screens) resume(k keptScreens) {
	v.opened, v.leftAt = k.Opened, max(0, k.LeftAt)
	v.leftView.resume(k.LeftTop)
}

// keptScreens is what survives a restart of the window.
type keptScreens struct {
	Opened  string `json:"opened,omitempty"`
	LeftAt  int    `json:"leftAt,omitempty"`
	LeftTop int    `json:"leftTop,omitempty"`
}

// taskFinished is true for a task that nobody works on any more.
func taskFinished(t domain.Record) bool {
	switch strings.ToLower(strings.TrimSpace(itemStatus(t))) {
	case "done", "cancelled", "canceled":
		return true
	}
	return false
}

func taskFinishedFor(t domain.Record, s page.Snapshot) bool {
	return isTaskTerminal(t, s) || taskFinished(t)
}

// taskForest answers which root task each task is under, for all tasks whatever the filters.
type taskForest struct {
	built             bool
	version, settings int64
	layout            string // what ui.tasks_list says
	twoScreens        bool
	byID              map[string]domain.Record
	rootOf            map[string]string
	roots             []domain.Record // in list order
	open              map[string]int  // by root task: how many tasks under it are still open
	trees             doneTrees
}

func (f *taskForest) of(s page.Snapshot) *taskForest {
	if f.built && projectionHost(s) != nil {
		return f
	}
	v, at, layout := page.Version(s, "task", "checklist", "checklist_item"), page.Version(s, "setting"), f.layout
	if !f.built || f.settings != at {
		layout = settingText(s, settingTasksList)
	}
	if !f.built || f.version != v || f.layout != layout {
		tasks := s.TaskTree()
		*f = plantForest(tasks, layout, s)
		if len(tasks) == 0 {
			tasks = allTasks(s)
		}
		if items := unfilteredChecklistItems(s); len(items) > 0 {
			combined := make([]domain.Record, 0, len(tasks)+len(items))
			combined = append(combined, tasks...)
			combined = append(combined, items...)
			f.trees = readDoneTrees(combined, s)
		} else {
			f.trees = readDoneTrees(tasks, s)
		}
		f.built, f.version, f.layout = true, v, layout
	}
	f.settings = at
	return f
}

func plantForest(tasks []domain.Record, layout string, s page.Snapshot) taskForest {
	f := taskForest{twoScreens: strings.EqualFold(layout, tasksListRoots)}
	if !f.twoScreens {
		return f
	}
	f.byID = make(map[string]domain.Record, len(tasks))
	f.rootOf = make(map[string]string, len(tasks))
	f.open = map[string]int{}
	for _, t := range tasks {
		f.byID[t.ID] = t
	}
	for _, t := range tasks {
		var path []string
		cur := t.ID
		for f.rootOf[cur] == "" {
			path = append(path, cur)
			parent := strings.TrimSpace(f.byID[cur].StringProp("parentId"))
			if _, ok := f.byID[parent]; !ok || slices.Contains(path, parent) {
				f.rootOf[cur] = cur
				break
			}
			cur = parent
		}
		root := f.rootOf[cur]
		for _, id := range path {
			f.rootOf[id] = root
		}
		if root == t.ID {
			f.roots = append(f.roots, t)
		} else if !taskFinishedFor(t, s) && !isBlankSpacerTask(t) {
			f.open[root]++
		}
	}
	return f
}

func (f *taskForest) doneTrees() doneTrees { return f.trees }

func (f *taskForest) hasTwoScreens() bool { return f.twoScreens }

func (f *taskForest) root(id string) string { return f.rootOf[id] }

func (f *taskForest) isRoot(id string) bool { return id != "" && f.rootOf[id] == id }

func (f *taskForest) openUnder(id string) int { return f.open[id] }

func (f *taskForest) task(id string) domain.Record { return f.byID[id] }

// parentIn is the nearest task above t that in holds, so that a filter that leaves out the
// tasks between does not cut t off from the opened task.
func (f *taskForest) parentIn(t domain.Record, in map[string]bool) string {
	cur := t
	for range len(f.byID) {
		parent := strings.TrimSpace(cur.StringProp("parentId"))
		next, ok := f.byID[parent]
		if !ok {
			return ""
		}
		if in[parent] {
			return parent
		}
		cur = next
	}
	return ""
}

// rootRows are the root tasks that shown has something of, itself or under it. Finished ones
// are left out unless they still have open tasks, onPurpose is true or keep names them.
func (f *taskForest) rootRows(shown []domain.Record, onPurpose bool, s page.Snapshot, keep ...string) []domain.Record {
	has := make(map[string]bool, len(f.roots))
	for _, t := range shown {
		has[f.rootOf[t.ID]] = true
	}
	out := make([]domain.Record, 0, len(has))
	for _, t := range f.roots {
		if !has[t.ID] {
			continue
		}
		if onPurpose || !taskFinishedFor(t, s) || f.open[t.ID] > 0 || slices.Contains(keep, t.ID) {
			out = append(out, t)
		}
	}
	return out
}

// under are the tasks of shown below the root task id, without that one.
func (f *taskForest) under(id string, shown []domain.Record) []domain.Record {
	var out []domain.Record
	for _, t := range shown {
		if t.ID != id && f.rootOf[t.ID] == id {
			out = append(out, t)
		}
	}
	return out
}

func (p *Page) twoScreens(s page.Snapshot) bool { return !p.modal && p.forest.of(s).hasTwoScreens() }

// openedTask is the root task whose tree is on screen, or "" while the root tasks are.
func (p *Page) openedTask(s page.Snapshot) string {
	if id := p.screens.openedID(); id != "" && p.twoScreens(s) && p.forest.of(s).isRoot(id) {
		return id
	}
	return ""
}

// onRootScreen is true while the page lists the root tasks alone.
func (p *Page) onRootScreen(s page.Snapshot) bool { return p.twoScreens(s) && p.openedTask(s) == "" }

// listGuards say to the bindings which screen has the keys, and whether the task under the
// cursor is unfolded in it. There are none while the hub or the dock has the keys.
func (p *Page) listGuards(focused domain.Record, s page.Snapshot) map[string]string {
	if !p.twoScreens(s) || p.b.isEditing() || p.hubFocused(s) || p.dockFocused(s) {
		return nil
	}
	if p.onRootScreen(s) {
		return map[string]string{"tasksList": "roots"}
	}
	guards := map[string]string{"tasksList": "one"}
	fv := p.foldView(s)
	if p.foldingEnabled(s) && fv.hasChildren(focused.ID) && !fv.isHeading(focused.ID) && !fv.isFolded(focused.ID) {
		guards["taskUnfolded"] = "true"
	}
	return guards
}

// at is the row of the cursor among n. Under the Tasks modal the shared cursor is the modal's,
// so the page stays where it was.
func (p *Page) at(n int) int {
	if p.screens.isCovered() {
		_, at := p.screens.focus()
		return clamp(at, n)
	}
	return p.b.at(n)
}

// showsDoneRoots is true when finished root tasks are asked for: by the Done view or a search.
func (p *Page) showsDoneRoots(view int, s page.Snapshot) bool {
	return view == doneViewIndex || strings.TrimSpace(s.Search()) != ""
}

func (p *Page) rootRows(shown []domain.Record, view int, s page.Snapshot) []domain.Record {
	keep := []string{p.screens.doneShown()}
	if p.b.isEditing() {
		keep = append(keep, p.b.editingID())
	}
	rows := p.forest.of(s).rootRows(shown, p.showsDoneRoots(view, s), s, keep...)
	if view == doneViewIndex { // done tasks under an open one are listed in it
		rows = slices.DeleteFunc(rows, func(t domain.Record) bool { return !taskFinishedFor(t, s) })
	}
	return rows
}

// screenView is the fold view of the screen that is shown, for the tasks that the view, the
// scope, Today and the search leave.
func (p *Page) screenView(base []domain.Record, s page.Snapshot) taskFoldView {
	f := p.forest.of(s)
	opened := p.openedTask(s)
	day := p.days.of(s, todayISO(s))
	if opened == "" {
		fv := buildTaskFoldView(p.rootRows(base, p.view, s), nil, false).withToday(day)
		fv = fv.asRoots(foundUnder(f, base, tasksFinder(s)))
		return fv
	}
	if q := p.screens.wholeUnder(); q != "" && q == strings.TrimSpace(s.Search()) {
		base = s.TaskTree()
	}
	rows := append([]domain.Record{f.task(opened)}, f.under(opened, base)...)
	in := make(map[string]bool, len(rows))
	for _, t := range rows {
		in[t.ID] = true
	}
	isCollapsed := p.collapsedFn(s)
	return foldViewWith(rows,
		func(t domain.Record) string {
			if t.ID == opened {
				return ""
			}
			return f.parentIn(t, in)
		},
		func(id string) bool { return id != opened && isCollapsed(id) },
		p.foldingEnabled(s)).withToday(day).headedBy(opened)
}

// foundUnder counts, by root task, what the search finds under it.
func foundUnder(f *taskForest, base []domain.Record, m domain.FilterMatcher) map[string]int {
	if m.IsEmpty() {
		return nil
	}
	found := map[string]int{}
	for _, t := range base {
		root := f.root(t.ID)
		if root == t.ID {
			continue
		}
		if _, ok := m.MatchRecord(t, "title"); ok {
			found[root]++
		}
	}
	return found
}

// countOnScreen is how many tasks of one view the screen would list.
func (p *Page) countOnScreen(tasks []domain.Record, view int, s page.Snapshot) int {
	if !p.twoScreens(s) {
		return len(tasks)
	}
	if opened := p.openedTask(s); opened != "" {
		return len(p.forest.of(s).under(opened, tasks))
	}
	return len(p.rootRows(tasks, view, s))
}

// openList shows a root task with its whole tree under it. For a task deeper down it opens the
// root task that it is in, with the cursor on it.
func (p *Page) openList(taskID string, s page.Snapshot) []page.Effect {
	if !p.twoScreens(s) {
		return []page.Effect{page.Status{Text: "Tasks shows one tree: set Tasks List to roots to open one task at a time"}}
	}
	if taskID == "" {
		if vis := p.visible(s); len(vis) > 0 {
			taskID = vis[p.at(len(vis))].ID
		}
	}
	f := p.forest.of(s)
	root := f.root(taskID)
	if root == "" {
		return []page.Effect{page.Status{Text: "No task to open"}}
	}
	if root != taskID {
		p.expandAncestors(taskID, s.TaskTree())
		p.bringOn(taskID, s)
		p.b.selectByID(p.visible(s), taskID)
		return nil
	}
	p.turnScreen(root)
	rows := p.visible(s)
	q := strings.TrimSpace(s.Search())
	if len(rows) == 1 && q != "" { // the search only found the task itself: show what is in it
		p.screens.showWhole(q)
		rows = p.visible(s)
	}
	at := min(1, len(rows)-1)
	if m := tasksFinder(s); !m.IsEmpty() {
		for i := 1; i < len(rows); i++ {
			if _, ok := m.MatchRecord(rows[i], "title"); ok {
				at = i
				break
			}
		}
	}
	p.b.selectAt(at, len(rows))
	return []page.Effect{page.Status{Text: page.JoinHints(
		foldLabel(f.task(root)),
		page.Hint("goes back to all tasks", page.ActionKeyIn(s, "task.leave_list", "minor.page.tasks", "backspace")),
	)}}
}

// leaveList goes back to the root tasks: to the task that was open, or to the row where it was
// when it is not listed any more.
func (p *Page) leaveList(s page.Snapshot) []page.Effect {
	opened := p.openedTask(s)
	if opened == "" {
		return []page.Effect{page.Status{Text: "These are all root tasks"}}
	}
	p.revealedID = ""
	at := p.turnScreen("")
	if rows := p.visible(s); !p.b.selectByID(rows, opened) {
		p.b.selectAt(at, len(rows))
	}
	return nil
}

// turnScreen changes the screen, and its scrolling with it. It returns the row where the root tasks
// were left.
func (p *Page) turnScreen(id string) int {
	if id == "" {
		at, view := p.screens.leave()
		p.oScroll = view
		return at
	}
	p.screens.enter(id, p.b.rawIdx(), p.oScroll)
	p.oScroll.reset()
	return 0
}

// bringOn turns to the screen that lists a task, before the cursor goes to it.
func (p *Page) bringOn(taskID string, s page.Snapshot) {
	if !p.twoScreens(s) {
		return
	}
	root, opened := p.forest.of(s).root(taskID), p.openedTask(s)
	switch {
	case root == "" || root == opened:
	case root != taskID:
		p.turnScreen(root)
	case opened != "":
		p.turnScreen("")
	}
}

// bringHome shows a task that something else led to, even a finished root task.
func (p *Page) bringHome(taskID string, s page.Snapshot) {
	if p.twoScreens(s) && taskFinishedFor(p.forest.of(s).task(taskID), s) {
		p.screens.showDone(taskID)
	}
	p.bringOn(taskID, s)
}

// moveOffDone takes a finished root task that was only shown because something led to it off the
// list, once the cursor has moved to another row. The cursor stays on that row's task.
func (p *Page) moveOffDone(s page.Snapshot) {
	done, vis := p.screens.doneShown(), p.visible(s)
	if done == "" || len(vis) == 0 {
		return
	}
	if on := vis[p.at(len(vis))].ID; on != done {
		p.screens.showDone("")
		p.b.selectByID(p.visible(s), on)
	}
}

// returnTo puts the cursor back where the navigation history says it was.
func (p *Page) returnTo(ref string, at int, s page.Snapshot) {
	if !p.twoScreens(s) {
		p.b.setRawIdx(at)
		return
	}
	kind, id, _ := strings.Cut(ref, ":")
	if kind != "task" {
		rec, _ := s.Record(domain.Ref{Kind: kind, ID: id})
		id = rec.StringProp("taskId")
	}
	p.bringHome(id, s)
	p.b.selectByID(p.visible(s), id)
}

// noteFocus remembers the task under the cursor, so that the cursor can stay on it when other
// rows come and go. The Tasks modal starts there.
func (p *Page) noteFocus(s page.Snapshot) {
	if p.modal || p.screens.isCovered() {
		return
	}
	id, at := "", 0
	if p.twoScreens(s) {
		if vis := p.visible(s); len(vis) > 0 {
			at = p.b.at(len(vis))
			id = vis[at].ID
		}
	}
	p.screens.note(id, at)
	p.b.standOn(id)
}

// settleScreens brings the screens in line with the tasks as they are now.
func (p *Page) settleScreens(covered bool, s page.Snapshot) {
	if !p.twoScreens(s) {
		if p.screens.openedID() != "" {
			p.screens = screens{}
		}
		p.screens.cover(false)
		return
	}
	if covered {
		p.screens.cover(true)
		return
	}
	p.uncover(s)
	id, at := p.screens.focus()
	if was := p.screens.openedID(); was != "" && p.openedTask(s) == "" {
		// The opened task is gone, or it went under another one.
		left := p.turnScreen("")
		p.b.setRawIdx(left)
		at = -1
		if root := p.forest.of(s).root(was); root != "" {
			p.bringOn(was, s)
			p.b.selectByID(p.visible(s), cmp.Or(id, was))
		}
	}
	vis := p.visible(s)
	if len(vis) > 0 && id != "" && p.b.rawIdx() == at && vis[p.b.at(len(vis))].ID != id {
		p.b.selectByID(vis, id)
	}
}

// uncover gives the page its own cursor back after the Tasks modal.
func (p *Page) uncover(s page.Snapshot) {
	if p.modal {
		return
	}
	if lent := p.b.takeBack(); p.twoScreens(s) && (lent || p.screens.isCovered()) {
		_, at := p.screens.focus()
		p.b.setRawIdx(at)
		p.screens.cover(false)
	}
}

// foldOnScreen is what folding does with a screen: unfolding a root task opens it, folding the
// opened one closes it. It is false where the subtree is folded in place.
func (p *Page) foldOnScreen(state, taskID string, s page.Snapshot) ([]page.Effect, bool) {
	if !p.twoScreens(s) || strings.HasSuffix(state, "_all") {
		return nil, false
	}
	vis := p.visible(s)
	if taskID == "" && len(vis) > 0 {
		taskID = vis[p.at(len(vis))].ID
	}
	opened := p.openedTask(s)
	if opened == "" {
		if state == "collapse" {
			return []page.Effect{page.Status{Text: "No task is open here"}}, true
		}
		return p.openList(taskID, s), true
	}
	if taskID == opened {
		if state == "expand" {
			return []page.Effect{page.Status{Text: foldLabel(p.forest.of(s).task(opened)) + " is open already"}}, true
		}
		return p.leaveList(s), true
	}
	fv := p.foldView(s)
	if fv.parent(taskID) == opened && (!fv.hasChildren(taskID) || state == "collapse" && fv.isFolded(taskID)) {
		return []page.Effect{page.Status{Text: page.JoinHints(
			"No subtasks to fold here",
			page.Hint("goes back to all tasks", page.ActionKeyIn(s, "task.leave_list", "minor.page.tasks", "h")),
		)}}, true
	}
	return nil, false
}

// screenGapBefore says whether a blank line goes above row i: under the heading, and after an
// unfolded branch of the opened task. The root tasks stand close together.
func screenGapBefore(tasks []domain.Record, fv taskFoldView, i int) bool {
	if fv.onlyRoots() || i <= 0 || i >= len(tasks) {
		return false
	}
	return i == 1 || taskDepth(tasks[i], fv) == 1 && taskDepth(tasks[i-1], fv) > 1
}

// rootCount is the short count beside a root task: what the search found in it, or how much of
// it is done. A finished task that still has open ones says how many.
func (p *Page) rootCount(t domain.Record, fv taskFoldView, pal render.Palette) (string, vt.Color) {
	if fv.isSearched() {
		if n := fv.foundIn(t.ID); n > 0 {
			return fmt.Sprintf("%d", n), pal.Cyan
		}
		return "", pal.TextDim
	}
	if n := p.forest.openUnder(t.ID); n > 0 && (p.forest.doneTrees().done[t.ID] || taskFinished(t)) {
		return fmt.Sprintf("%d open", n), pal.Amber
	}
	return doneRatio(p.index.subtasksOf(t.ID), pal)
}

const (
	defaultTasksViewKey     = "alt+v"
	defaultTodayViewKey     = "alt+y"
	defaultTasksHubSplitKey = "g H"
)

// drawEmptyList says, under the heading, why an opened task lists nothing.
func (p *Page) drawEmptyList(c page.Canvas, list render.Rect, y int, view string, s page.Snapshot) {
	msg := page.JoinHints("No tasks in here yet", page.Hint("adds the first one", page.CommandKey(s, "tasks", "insert_below", 0, "o")))
	if p.forest.of(s).hasUnder(p.openedTask(s)) {
		msg = page.JoinHints("Nothing in here for the "+view+" view", page.Hint("switch", page.ActionKeyIn(s, "task.hub_cycle_view", "minor.page.tasks", defaultTasksViewKey)))
		if p.todayOnly {
			msg = page.JoinHints("Nothing in here for this day", page.Hint("exit today", page.CommandKey(s, "tasks", "toggle_today", 0, "Y")))
		}
		if strings.TrimSpace(s.Search()) != "" {
			msg = page.JoinHints("Nothing in here for this search", page.Hint("clear", "esc"))
		}
	}
	if y < list.Y+list.H {
		p.say(c, list.X+7, y, list.W-8, msg, s)
	}
}

func (f *taskForest) hasUnder(id string) bool {
	for other, root := range f.rootOf {
		if root == id && other != id {
			return true
		}
	}
	return false
}
