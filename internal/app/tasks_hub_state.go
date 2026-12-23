package app

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
)

var taskTabs = []string{"overview", "lanes", "panes", "artifacts", "thread"}
var workViews = []string{"all", "active", "needs_you", "done"}
var viewLabels = []string{"All", "Active", "Needs You", "Done"}

func (a *App) hubSplit() bool {
	w, h := a.screen.Size()
	if a.ui.inspectorOpen && w >= 86 {
		w -= 36
	}
	return w >= 88 && h >= 7 && a.settingBool("ui.tasks_hub_split", true)
}

func (a *App) hubFocused() bool {
	return a.ui.page == pageTasks && !a.tasksModalOpen() && a.ui.taskHubFocus && a.hubSplit()
}

func hubPaneID(r domain.Record) string {
	if r.Kind == "pane" {
		return r.ID
	}
	id := r.StringProp("paneId")
	if r.Kind == "run" {
		for _, step := range pipeline.ParseStepLogs(r) {
			if step.PaneID != "" {
				id = step.PaneID
				if step.Status == "running" {
					break
				}
			}
		}
	}
	return id
}

// orderLaneTree sorts lanes parent-first in creation order so child lanes always
// appear directly beneath their parent instead of floating above it.
func orderLaneTree(lanes []domain.Record) []domain.Record {
	if len(lanes) <= 1 {
		return lanes
	}
	sorted := slices.Clone(lanes)
	slices.SortStableFunc(sorted, func(a, b domain.Record) int {
		if d := a.CreatedAt.Compare(b.CreatedAt); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	present := map[string]bool{}
	for _, l := range sorted {
		present[l.ID] = true
	}
	children := map[string][]domain.Record{}
	var roots []domain.Record
	for _, l := range sorted {
		pid := l.StringProp("parentId")
		if pid != "" && present[pid] {
			children[pid] = append(children[pid], l)
		} else {
			roots = append(roots, l)
		}
	}
	out := make([]domain.Record, 0, len(sorted))
	visited := map[string]bool{}
	var walk func([]domain.Record)
	walk = func(list []domain.Record) {
		for _, l := range list {
			if visited[l.ID] {
				continue
			}
			visited[l.ID] = true
			out = append(out, l)
			walk(children[l.ID])
		}
	}
	walk(roots)
	walk(sorted)
	return out
}

// Group each linked record under its task and ancestors once, even when
// multiple links lead to the same ancestor.
type hubGroups [4][]domain.Record

func (a *App) hubIndex() map[string]hubGroups {
	c := &a.ui.cache
	parents := map[string]string{}
	for _, t := range c.taskTree {
		parents[t.ID] = t.StringProp("parentId")
	}
	index := map[string]hubGroups{}
	add := func(n int, r domain.Record, ids ...string) {
		seen := map[string]bool{}
		for _, id := range ids {
			for ; id != "" && !seen[id]; id = parents[id] {
				seen[id] = true
				g := index[id]
				g[n] = append(g[n], r)
				index[id] = g
			}
		}
	}
	runTasks, paneTasks := map[string][]string{}, map[string][]string{}
	for _, rs := range [][]domain.Record{orderLaneTree(c.lanes), c.runs} {
		for _, r := range rs {
			ids := append([]string{r.StringProp("taskId")}, c.tracks[r.Ref()]...)
			ids = append(ids, a.linkedTaskIDs(r.Ref())...)
			add(0, r, ids...)
			runTasks[r.ID] = ids
			if id := hubPaneID(r); id != "" {
				paneTasks[id] = append(paneTasks[id], ids...)
			}
		}
	}
	panes := map[string]domain.Record{}
	var order []string
	put := func(r domain.Record) {
		if _, ok := panes[r.ID]; !ok {
			order = append(order, r.ID)
		}
		panes[r.ID] = r
		paneTasks[r.ID] = append(paneTasks[r.ID], r.StringProp("taskId"))
	}
	for _, r := range c.savedPanes {
		put(r)
	}
	for _, p := range a.mux.List() {
		put(a.livePaneRecord(p))
	}
	for _, id := range order {
		paneTasks[id] = append(paneTasks[id], a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: id})...)
		add(1, panes[id], paneTasks[id]...)
	}
	for _, rs := range [][]domain.Record{c.questions, c.documents, c.prs, c.snippets, c.links, c.videos, c.turns} {
		for _, r := range rs {
			ids := append([]string{r.StringProp("taskId")}, paneTasks[r.StringProp("paneId")]...)
			ids = append(ids, a.linkedTaskIDs(r.Ref())...)
			if r.Kind == "turn" {
				add(3, r, ids...)
			} else {
				ids = append(ids, runTasks[r.StringProp("runId")]...)
				add(2, r, ids...)
			}
		}
	}
	return index
}

func taskViews(tasks []domain.Record, index map[string]hubGroups) [4][]domain.Record {
	var views [4][]domain.Record
	views[0] = tasks
	for _, t := range tasks {
		status := t.StringProp("status")
		if status == "done" {
			views[3] = append(views[3], t)
		} else {
			views[1] = append(views[1], t)
		}
		g := index[t.ID]
		if status == "blocked" || status == "review" ||
			slices.ContainsFunc(g[1], func(r domain.Record) bool { return r.BoolProp("alive") && r.StringProp("runStatus") == "needs_input" }) ||
			slices.ContainsFunc(g[2], func(r domain.Record) bool { return r.Kind == "question" && r.StringProp("status") == "open" }) ||
			slices.ContainsFunc(g[3], func(r domain.Record) bool { return r.BoolProp("unread") }) {
			views[2] = append(views[2], t)
		}
	}
	return views
}

func (a *App) activeTodayFilterDate() string {
	if !a.tasksModalOpen() && a.ui.page == pageTasks && a.ui.taskTodayOnly {
		return cmp.Or(a.ui.taskTodayDate, todayISO())
	}
	if a.ui.page == pageToday || a.ui.overlay == overlayToday {
		return a.activeTodayDate()
	}
	return ""
}

// tasksWithTodayAncestors selects every task in candidates that is on date PLUS
// every ancestor in its parent chain (parent -> parent -> ... -> root) from allTasks,
// emitted in tree order so Today views never display floating subtasks.
func tasksWithTodayAncestors(allTasks, candidates []domain.Record, date string) []domain.Record {
	if date == "" {
		date = todayISO()
	}
	byID := make(map[string]domain.Record, len(allTasks))
	for _, tk := range allTasks {
		byID[tk.ID] = tk
	}
	included := map[string]bool{}
	for _, tk := range candidates {
		if !taskOnDate(tk, date) {
			continue
		}
		included[tk.ID] = true
		pid := tk.StringProp("parentId")
		seen := map[string]bool{tk.ID: true}
		for pid != "" && !seen[pid] {
			seen[pid] = true
			included[pid] = true
			parent, ok := byID[pid]
			if !ok {
				break
			}
			pid = parent.StringProp("parentId")
		}
	}
	if len(included) == 0 {
		return nil
	}
	out := make([]domain.Record, 0, len(included))
	for _, tk := range allTasks {
		if included[tk.ID] {
			out = append(out, tk)
		}
	}
	return out
}

func (a *App) visibleTasks() []domain.Record {
	if a.tasksModalOpen() {
		return a.ui.cache.tasks
	}
	base := a.ui.cache.tasks
	if a.ui.taskView != 0 {
		base = taskViews(base, a.hubIndex())[a.ui.taskView]
	}
	if a.ui.taskTodayOnly {
		date := cmp.Or(a.ui.taskTodayDate, todayISO())
		return tasksWithTodayAncestors(a.ui.cache.tasks, base, date)
	}
	return base
}

func (a *App) hubTask() (domain.Record, bool) {
	tasks := a.visibleTasks()
	if len(tasks) == 0 {
		return domain.Record{}, false
	}
	return tasks[clampIdx(a.ui.taskIdx, len(tasks))], true
}

func hubSections(g hubGroups, tab int, expanded ...[4]bool) hubGroups {
	var exp [4]bool
	if len(expanded) > 0 {
		exp = expanded[0]
	}
	slices.SortFunc(g[3], func(a, b domain.Record) int {
		if d := a.CreatedAt.Compare(b.CreatedAt); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for i, limit := range []int{3, 3, 4, 4} {
		if tab != 0 {
			if tab != i+1 {
				g[i] = nil
			}
			continue
		}
		if exp[i] {
			continue
		}
		if len(g[i]) > limit {
			if i == 3 {
				g[i] = g[i][len(g[i])-limit:]
			} else {
				g[i] = g[i][:limit]
			}
		}
	}
	return g
}

func (a *App) hubRows(t domain.Record) []domain.Record {
	groups := hubSections(a.hubIndex()[t.ID], a.ui.taskHubTab, a.ui.hubExpandedSec)
	return slices.Concat(groups[:]...)
}

// hubFocusedSection returns which Overview section (0..3) owns the currently focused Hub row.
func (a *App) hubFocusedSection(t domain.Record) int {
	groups := hubSections(a.hubIndex()[t.ID], a.ui.taskHubTab, a.ui.hubExpandedSec)
	idx := a.ui.taskHubIdx
	off := 0
	for i, rs := range groups {
		if idx >= off && idx < off+len(rs) {
			return i
		}
		off += len(rs)
	}
	return 2 // default to Artifacts & Questions
}

func (a *App) toggleHubSectionExpand(t domain.Record) {
	sec := a.hubFocusedSection(t)
	a.ui.hubExpandedSec[sec] = !a.ui.hubExpandedSec[sec]
	names := []string{"Lanes & Runs", "Agent Panes", "Artifacts & Questions", "Agent Thread"}
	state := "expanded (showing all)"
	if !a.ui.hubExpandedSec[sec] {
		state = "collapsed (preview)"
	}
	a.setStatus(names[sec]+" "+state, false)
}

func (a *App) activateHubRow() {
	r, ok := a.focusedRecord()
	if !ok || r.Kind == "task" {
		return
	}
	switch r.Kind {
	case "turn":
		a.toggleFeedExpand()
	case "question":
		a.openQuestionsPageFor(r)
	default:
		if r.Kind == "lane" || r.Kind == "run" || r.Kind == "pane" {
			id := hubPaneID(r)
			for i, p := range a.mux.List() {
				if p.Alive && p.ID == id {
					a.ui.agentIdx = i
					a.ui.agentContextFocus = false
					a.runAction("pane.attach", map[string]any{"id": id})
					return
				}
			}
		}
		a.openRecordShow(r.Ref())
	}
}

func (a *App) hubAction(id string, args map[string]any) bool {
	if !strings.HasPrefix(id, "task.hub_") {
		return false
	}
	u := a.ui
	advance := func(options []string, pos int, key string) int {
		if i := slices.Index(options, domain.FormatValue(args[key])); i >= 0 {
			return i
		}
		return cycle(pos, 1, len(options))
	}
	switch id {
	case "task.hub_cycle_view":
		u.taskView = advance(workViews, u.taskView, "view")
		u.taskIdx = clampIdx(u.taskIdx, len(a.visibleTasks()))
		u.taskHubIdx = 0
	case "task.hub_cycle_tab":
		u.taskHubTab = advance(taskTabs, u.taskHubTab, "tab")
		u.taskHubIdx = 0
	case "task.hub_toggle_split":
		_, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.tasks_hub_split"}, "value", !a.settingBool("ui.tasks_hub_split", true))
		if err != nil {
			a.setStatus(err.Error(), true)
		}
		a.refreshCacheIfNeeded()
		if !a.hubSplit() {
			u.taskHubFocus = false
		}
	case "task.hub_compose", "task.hub_pick_target":
		t, ok := a.hubTask()
		if !ok || !a.hubSplit() || a.tasksModalOpen() || u.page != pageTasks {
			w, _ := a.screen.Size()
			if ok && u.page == pageTasks && !a.tasksModalOpen() && u.inspectorOpen && w >= 88 && a.settingBool("ui.tasks_hub_split", true) {
				a.setStatus("Hub needs space — press I to toggle Inspector (or widen terminal)", false)
			} else {
				a.setStatus("Select a task and open the hub (g H, 88 columns)", false)
			}
			return true
		}
		if id == "task.hub_pick_target" {
			if pane, _ := args["paneId"].(string); pane != "" {
				u.hubTargets[t.ID] = pane
			} else {
				a.pickHubTarget(t)
			}
		} else {
			u.composingTask = t.ID
			u.taskHubFocus = true
			u.majorMode = "insert"
			u.taskHubBuf.Set(u.hubDrafts[t.ID])
			u.hubHistoryIdx = len(u.hubHistory)
		}
	default:
		return false
	}
	return true
}

func (a *App) hubTarget(t domain.Record) string {
	target := a.ui.hubTargets[t.ID]
	if target != "" && target != "__new__" {
		if p, ok := a.mux.Get(target); ok && p.Alive {
			return p.Title
		}
		return target + " (exited)"
	}
	label := "New " + cmp.Or(t.StringProp("harness"), a.defaultHarness()) + " pane"
	if target != "" {
		return label
	}
	// Cached tasks are parent-first, so one pass also handles deep descendants.
	tree := []domain.Record{t}
	ids := map[string]bool{t.ID: true}
	for _, child := range a.ui.cache.taskTree {
		if ids[child.StringProp("parentId")] {
			ids[child.ID] = true
			tree = append(tree, child)
		}
	}
	rawPanes := a.mux.List()
	enriched := make([]mux.PaneInfo, len(rawPanes))
	for i, raw := range rawPanes {
		p := a.enrichPaneInfo(raw)
		if !ids[p.TaskID] {
			for _, tid := range a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}) {
				if ids[tid] {
					p.TaskID = tid
					if tid == t.ID {
						break
					}
				}
			}
		}
		enriched[i] = p
	}
	if id := dispatch.TaskPromptTarget(tree, enriched); id != "" {
		label = a.paneTitleByID(id)
	}
	return label + " (auto)"
}

func (a *App) pickHubTarget(t domain.Record) {
	linked := map[string]bool{}
	for _, p := range a.hubIndex()[t.ID][1] {
		linked[p.ID] = true
	}
	var items, other []pickerItem
	for _, raw := range a.mux.List() {
		p := a.enrichPaneInfo(raw)
		if p.Alive {
			detail := a.taskTitleByID(p.TaskID)
			if detail == "" {
				detail = p.Harness
			}
			it := pickerItem{id: p.ID, label: p.Title, badge: p.Status, detail: detail, color: p.Status}
			if linked[p.ID] {
				it.badge = "TASK " + p.Status
				items = append(items, it)
			} else {
				other = append(other, it)
			}
		}
	}
	items = append(items, pickerItem{id: "__new__", label: "New " + cmp.Or(t.StringProp("harness"), a.defaultHarness()) + " pane", detail: "Spawn fresh session"})
	a.openPicker("Target for "+t.Title(), "Choose an agent or type title to spawn & target", append(items, other...), func(it pickerItem) { a.ui.hubTargets[t.ID] = it.id })
	a.enablePickerCreate("pane")
}

func (a *App) hubHistoryStep(delta int) {
	u := a.ui
	if u.hubHistoryIdx == len(u.hubHistory) {
		u.hubScratch = u.taskHubBuf.String()
	}
	u.hubHistoryIdx = clampIdx(u.hubHistoryIdx+delta, len(u.hubHistory)+1)
	text := u.hubScratch
	if u.hubHistoryIdx < len(u.hubHistory) {
		text = u.hubHistory[u.hubHistoryIdx]
	}
	u.taskHubBuf.Set(text)
}

func (a *App) stopHubInput() {
	u := a.ui
	u.hubDrafts[u.composingTask] = u.taskHubBuf.String()
	u.composingTask = ""
	u.majorMode = "normal"
	u.taskHubBuf.ClampNormal()
}

func (a *App) hubInput(k keymap.Key) {
	u := a.ui
	switch k.Name {
	case "esc":
		a.stopHubInput()
	case "alt+enter", "shift+enter", "ctrl+j":
		u.taskHubBuf.InsertText("\n")
	case "enter", "ctrl+s":
		if u.pasting {
			u.taskHubBuf.InsertText("\n")
			return
		}
		id, text := u.composingTask, u.taskHubBuf.String()
		if strings.TrimSpace(text) == "" {
			a.setStatus("Type a prompt before sending (esc to cancel)", false)
			return
		}
		args := map[string]any{"id": id, "text": text}
		if target := u.hubTargets[id]; target == "__new__" {
			args["spawnNew"] = true
		} else if target != "" {
			args["paneId"] = target
		}
		res, err := a.dispatcher.Execute(context.Background(), "task.send_prompt", args)
		a.stopHubInput()
		if err != nil {
			a.setStatus(err.Error(), true)
			return
		}
		delete(u.hubDrafts, id)
		u.taskHubBuf.Clear()
		u.hubHistory = append(u.hubHistory, text)
		if u.taskHubTab != 0 {
			u.taskHubTab = 4
		}
		a.refreshCacheIfNeeded()
		t, _ := a.hubTask()
		u.taskHubIdx = max(0, len(a.hubRows(t))-1)
		a.setStatus(res.Message, false)
	}
}

func (a *App) laneStrips() map[string][][]string {
	out := map[string][][]string{}
	if !a.settingBool("ui.tasks_lane_strip", true) {
		return out
	}
	c := &a.ui.cache
	children := map[string][]domain.Record{}
	for _, l := range c.lanes {
		parent := l.StringProp("parentId")
		children[parent] = append(children[parent], l)
	}
	for _, rs := range [][]domain.Record{children[""], slices.Clone(c.runs)} {
		slices.SortStableFunc(rs, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
		for _, r := range rs {
			statuses := []string{cmp.Or(r.StringProp("laneStatus"), r.StringProp("status"))}
			if r.Kind == "run" {
				for _, s := range pipeline.ParseStepLogs(r) {
					statuses = append(statuses, s.Status)
				}
			} else {
				sub := children[r.ID]
				slices.SortStableFunc(sub, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
				for _, l := range sub {
					statuses = append(statuses, l.StringProp("laneStatus"))
				}
			}
			seen := map[string]bool{}
			for _, id := range append([]string{r.StringProp("taskId")}, c.tracks[r.Ref()]...) {
				if id != "" && !seen[id] {
					seen[id] = true
					out[id] = append(out[id], statuses)
				}
			}
		}
	}
	return out
}
