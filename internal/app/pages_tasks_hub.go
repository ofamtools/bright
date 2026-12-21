package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/pipeline"
	"bright/internal/render"
	"bright/internal/vt"
)

var taskTabs = []string{"overview", "lanes", "panes", "artifacts", "thread"}
var workViews = []string{"all", "active", "needs_you", "done"}
var viewLabels = []string{"All", "Active", "Needs You", "Done"}

func (a *App) hubSplit() bool {
	w, h := a.screen.Size()
	if a.ui.tasksDrawerOpen && w >= 100 {
		w -= 32
	}
	if a.ui.inspectorOpen && w >= 86 {
		w -= 36
	}
	return w >= 88 && h >= 7 && a.settingBool("ui.tasks_hub_split", true)
}

func (a *App) hubFocused() bool {
	return a.ui.page == pageTasks && !a.ui.tasksDrawerFocus && a.ui.taskHubFocus && a.hubSplit()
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
	for _, rs := range [][]domain.Record{c.lanes, c.runs} {
		for _, r := range rs {
			ids := append([]string{r.StringProp("taskId")}, c.tracks[r.Ref()]...)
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
		put(paneToRecord(p))
	}
	for _, id := range order {
		add(1, panes[id], paneTasks[id]...)
	}
	for _, rs := range [][]domain.Record{c.questions, c.documents, c.prs, c.snippets, c.links, c.videos, c.turns} {
		for _, r := range rs {
			ids := append([]string{r.StringProp("taskId")}, paneTasks[r.StringProp("paneId")]...)
			if r.Kind == "turn" {
				add(3, r, ids...)
			} else {
				add(2, r, append(ids, runTasks[r.StringProp("runId")]...)...)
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

func (a *App) visibleTasks() []domain.Record {
	if a.ui.tasksDrawerFocus || a.ui.taskView == 0 {
		return a.ui.cache.tasks
	}
	return taskViews(a.ui.cache.tasks, a.hubIndex())[a.ui.taskView]
}

func (a *App) hubTask() (domain.Record, bool) {
	tasks := a.visibleTasks()
	if len(tasks) == 0 {
		return domain.Record{}, false
	}
	return tasks[clampIdx(a.ui.taskIdx, len(tasks))], true
}

func hubSections(g hubGroups, tab int) hubGroups {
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
	groups := hubSections(a.hubIndex()[t.ID], a.ui.taskHubTab)
	return slices.Concat(groups[:]...)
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
		if !ok || !a.hubSplit() || u.tasksDrawerFocus || u.page != pageTasks {
			a.setStatus("Select a task and open the hub (g H, 88 columns)", false)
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
	if id := dispatch.TaskPromptTarget(tree, a.mux.List()); id != "" {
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
	for _, p := range a.mux.List() {
		if p.Alive {
			it := pickerItem{id: p.ID, label: p.Title, badge: p.Status, detail: p.TaskID}
			if linked[p.ID] {
				it.badge = "TASK " + p.Status
				items = append(items, it)
			} else {
				other = append(other, it)
			}
		}
	}
	items = append(items, pickerItem{id: "__new__", label: "New " + cmp.Or(t.StringProp("harness"), a.defaultHarness()) + " pane", detail: "Spawn fresh session"})
	a.openPicker("Target for "+t.Title(), "Choose an agent", append(items, other...), func(it pickerItem) { a.ui.hubTargets[t.ID] = it.id })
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

func (a *App) drawTasksPage(r render.Rect, p render.Palette) {
	u := a.ui
	idx := a.hubIndex()
	views := taskViews(u.cache.tasks, idx)
	tasks := views[u.taskView]
	u.taskIdx = clampIdx(u.taskIdx, len(tasks))
	split := a.hubSplit()
	if !split {
		u.taskHubFocus = false
	}
	if u.composingTask != "" && (!split || len(tasks) == 0 || tasks[u.taskIdx].ID != u.composingTask) {
		a.stopHubInput()
	}
	var labels []string
	for i, v := range views {
		label := fmt.Sprintf("%s (%d)", viewLabels[i], len(v))
		if i == u.taskView {
			label = "[" + label + "]"
		}
		labels = append(labels, label)
	}
	a.screen.DrawTruncated(r.X, r.Y, r.W, " Tasks  "+strings.Join(labels, "  ")+"   alt+v view · m message · g H hub", p.Accent, p.Surface, vt.AttrBold)
	r.Y++
	r.H--
	if split {
		left := max(36, r.W*42/100)
		right := render.Rect{X: r.X + left, Y: r.Y, W: r.W - left, H: r.H}
		r.W = left
		if len(tasks) == 0 {
			a.screen.DrawTruncated(right.X+1, right.Y, right.W-1, "Select or create a task to inspect its lanes, panes, artifacts and thread.", p.Muted, p.Bg, vt.AttrItalic)
		} else {
			t := tasks[u.taskIdx]
			a.drawHub(right, p, t, idx[t.ID])
		}
	}
	if len(tasks) == 0 {
		msg := "No tasks yet. Press o or n to create your first task."
		if u.taskView != 0 || u.searchBuf.Len() > 0 || len(u.cache.tasks) > 0 {
			msg = "No tasks in " + viewLabels[u.taskView] + " view — alt+v switch · esc clear"
		}
		a.screen.DrawTruncated(r.X+1, r.Y, r.W-2, msg, p.Muted, p.Bg, vt.AttrItalic)
		return
	}
	a.drawTaskOutline(r, p, tasks, idx)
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
			for _, id := range append([]string{r.StringProp("taskId")}, c.tracks[r.Ref()]...) {
				out[id] = append(out[id], statuses)
			}
		}
	}
	return out
}

func (a *App) drawTaskOutline(r render.Rect, p render.Palette, tasks []domain.Record, idx map[string]hubGroups) {
	strips := a.laneStrips()
	start := a.computeVariableScrollWindow("tasks_page", a.ui.taskIdx, len(tasks), r.H, func(i, first int) int {
		h := 1
		if i > first && tasks[i].IntProp("level") <= 1 {
			h++
		}
		if len(strips[tasks[i].ID]) > 0 {
			h++
		}
		return h
	})
	rendered := 0
	y, end := r.Y, r.X+r.W-1
	for i := start; i < len(tasks); i++ {
		t := tasks[i]
		level := max(1, t.IntProp("level"))
		if level == 1 && i > start {
			y++
		}
		if y >= r.Y+r.H {
			break
		}
		rendered++
		bg := p.Bg
		if i == a.ui.taskIdx && !a.ui.tasksDrawerFocus {
			bg = p.SurfaceHi
			if !a.ui.taskHubFocus {
				bg = p.FocusBg
				a.screen.DrawText(r.X, y, 1, "▌", p.Focus, bg, vt.AttrBold)
			}
			a.screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1}, ' ', p.Text, bg, 0)
		}
		x := r.X + 1 + min(3*(level-1), max(0, r.W-40))
		status := t.StringProp("status")
		glyph, col, _ := a.nounStyle("task", p)
		if status == "done" {
			glyph = "✓"
			col = p.Muted
		} else if status == "in_progress" {
			glyph = "●"
		}
		a.screen.DrawText(x, y, 2, glyph, col, bg, 0)
		x += 2
		g := idx[t.ID]
		right := end - 4
		if r.W >= 43 {
			right -= 15
		}
		if r.W >= 66 {
			right -= 13
			a.screen.DrawTruncated(end-12, y, 12, status, p.SemanticColor(status), bg, 0)
		}
		if r.W >= 43 {
			open := 0
			for _, rec := range g[2] {
				if rec.Kind == "question" && rec.StringProp("status") == "open" {
					open++
				}
			}
			for n, count := range []int{len(g[1]), len(g[0]), len(g[2]), len(g[3]), open} {
				label := []string{"▸", "⟳", "▤", "☵", "?"}[n]
				a.screen.DrawTruncated(right+4+n*3, y, 3, fmt.Sprintf("%s%d", label, count), p.Muted, bg, 0)
			}
		}
		a.screen.DrawText(right, y, 3, t.StringProp("priority"), p.SemanticColor(t.StringProp("priority")), bg, vt.AttrBold)
		width := max(1, right-x-1)
		if a.ui.taskEditing && t.ID == a.ui.taskEditID && !a.ui.tasksDrawerFocus {
			a.screen.DrawTruncated(x, y, width, a.ui.taskEditBuf.String(), p.Emerald, bg, vt.AttrBold)
			a.screen.SetCursor(x+min(width-1, a.ui.taskEditBuf.Cursor()), y, true)
		} else {
			if tags := t.Tags(); len(tags) > 0 && width > 33 {
				a.drawTagChips(right-15, y, right-1, tags, p)
				width -= 16
			}
			a.screen.DrawTruncated(x, y, width, cmp.Or(t.StringProp("title"), "(empty task)"), p.Text, bg, vt.AttrBold)
		}
		y++
		if len(strips[t.ID]) == 0 || y >= r.Y+r.H {
			continue
		}
		for _, chip := range strips[t.ID] {
			for j, s := range chip {
				if x >= end {
					break
				}
				mark, color := "▪", p.Muted
				switch s {
				case "passed", "done", "merged":
					color = p.Emerald
				case "running", "working", "active", "waiting":
					color = p.Amber
				case "review", "gate_api":
					color = p.Cyan
				case "blocked", "failed", "cancelled":
					color = p.Rose
				default:
					if j > 0 {
						mark = "▫"
					}
				}
				a.screen.DrawText(x, y, 1, mark, color, p.Bg, 0)
				x++
			}
			x += 2
		}
		y++
	}
	if r.W >= 86 {
		a.drawScrollBadge(end, r.Y-1, start, rendered, len(tasks), p, p.Surface)
	}
}

func (a *App) hubLines(r domain.Record, w int) []string {
	prop := r.StringProp
	detailed := a.ui.taskHubTab != 0
	switch r.Kind {
	case "turn":
		lines := []string{}
		for _, part := range []struct{ label, text string }{{"[You] ", prop("prompt")}, {"[Agent · " + prop("harness") + "] ", prop("response")}} {
			if part.text == "" {
				continue
			}
			if a.ui.feedExpanded[r.ID] {
				lines = append(lines, wrapMultiline(part.label+part.text, w)...)
			} else {
				lines = append(lines, part.label+strings.SplitN(part.text, "\n", 2)[0])
			}
		}
		if len(lines) == 0 {
			lines = append(lines, r.Title())
		}
		if detailed {
			badge := ""
			if r.BoolProp("unread") {
				badge = "● "
			}
			lines = append(lines, badge+prop("status")+" · "+a.paneTitleByID(prop("paneId")))
		}
		return lines
	case "pane":
		status := "exited"
		if p, ok := a.mux.Get(r.ID); ok && p.Alive {
			status = p.Status
		}
		lines := []string{r.Title() + "  [" + status + "]  " + prop("harness") + " " + prop("model")}
		if detailed && prop("cwd") != "" {
			lines = append(lines, prop("cwd"))
		}
		if status != "exited" {
			tail, _ := a.mux.RecentLines(r.ID, 4)
			if len(tail) == 0 {
				tail = []string{"(awaiting agent output…)"}
			}
			if !detailed {
				tail = tail[len(tail)-1:]
			}
			lines = append(lines, tail...)
		}
		return lines
	case "lane", "run":
		label := r.Title() + "  " + cmp.Or(prop("laneStatus"), prop("status")) + "  " + prop("currentStep") + " " + prop("branch")
		if prop("parentId") != "" {
			label = "  └ " + label
		}
		lines := []string{label}
		if detailed {
			for _, s := range pipeline.ParseStepLogs(r) {
				lines = append(lines, "  "+s.Name+"  "+s.Status)
			}
			if id := hubPaneID(r); id != "" {
				lines = append(lines, "▸ "+a.paneTitleByID(id))
			}
			for _, wt := range a.ui.cache.worktrees {
				if wt.ID == prop("worktreeId") || wt.StringProp("runId") == r.ID || (prop("taskId") != "" && wt.StringProp("taskId") == prop("taskId")) {
					lines = append(lines, wt.StringProp("branch")+" "+wt.StringProp("path"))
				}
			}
		}
		return lines
	}
	icon, _, _ := a.nounStyle(r.Kind, a.ui.cache.palette)
	return []string{icon + " " + r.Kind + "  " + r.Title() + "  " + prop("status") + " " + cmp.Or(prop("path"), prop("url"), prop("body"))}
}

func (a *App) drawHub(r render.Rect, p render.Palette, t domain.Record, groups hubGroups) {
	x, y, w := r.X+2, r.Y, r.W-3
	active := a.hubFocused()
	border := p.Border
	if active {
		border = p.Focus
	}
	a.screen.FillRect(render.Rect{X: r.X, Y: y, W: 1, H: r.H}, '▌', border, p.Bg, 0)
	a.screen.DrawTruncated(x, y, w, t.Title()+"  ["+t.StringProp("status")+"] ["+t.StringProp("priority")+"]", p.Text, p.Bg, vt.AttrBold)
	labels := []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"}
	if w >= 64 {
		for i, g := range groups {
			labels[i+1] += fmt.Sprintf("(%d)", len(g))
		}
	}
	labels[a.ui.taskHubTab] = "[" + labels[a.ui.taskHubTab] + "]"
	a.screen.DrawTruncated(x, y+1, w, strings.Join(labels, "  "), p.Cyan, p.Bg, vt.AttrBold)
	y += 2
	bottom := a.drawHubComposer(r, p, t)
	if bottom <= y {
		return
	}
	var lines []string
	var owners []int
	row := 0
	add := func(i int, s string) { lines = append(lines, s); owners = append(owners, i) }
	for i, rs := range hubSections(groups, a.ui.taskHubTab) {
		if a.ui.taskHubTab != 0 && a.ui.taskHubTab != i+1 {
			continue
		}
		if len(rs) == 0 {
			add(-1, []string{"No lanes or runs yet — p run pipeline", "No panes attached — a dispatch · m prompt", "No artifacts captured yet", "No agent messages yet — m compose"}[i])
			continue
		}
		if a.ui.taskHubTab == 0 {
			add(-1, []string{"LANES & RUNS", "AGENT PANES", "ARTIFACTS & QUESTIONS", "AGENT THREAD"}[i])
		}
		for _, rec := range rs {
			for _, line := range a.hubLines(rec, w) {
				add(row, line)
			}
			row++
		}
	}
	a.ui.taskHubIdx = clampIdx(a.ui.taskHubIdx, row)
	first := max(0, slices.Index(owners, a.ui.taskHubIdx))
	last := first
	for last+1 < len(lines) && owners[last+1] == a.ui.taskHubIdx {
		last++
	}
	start := max(0, min(first, last-(bottom-y)+1))
	for j := start; j < len(lines) && y < bottom; j++ {
		fg, bg := p.Text, p.Bg
		if owners[j] < 0 {
			fg = p.Muted
		} else if active && owners[j] == a.ui.taskHubIdx && a.ui.composingTask == "" {
			fg, bg = p.Focus, p.FocusBg
			a.screen.DrawText(x-1, y, 1, "▌", fg, bg, 0)
		}
		a.screen.DrawTruncated(x, y, w, lines[j], fg, bg, 0)
		y++
	}
}

func (a *App) drawHubComposer(r render.Rect, p render.Palette, t domain.Record) int {
	x, w := r.X+2, r.W-3
	text := a.ui.hubDrafts[t.ID]
	cursor := len([]rune(text))
	mode, col := "NORMAL · m compose · W target", p.Accent
	composing := a.ui.composingTask != ""
	if composing {
		mode, col = "INSERT · FOCUSED · enter send", p.Focus
		text = a.ui.taskHubBuf.String()
		cursor = a.ui.taskHubBuf.Cursor()
	}
	lines, row, column := wrapComposerText(text, cursor, w-3)
	height := min(4, len(lines), r.H-2)
	y := r.Y + r.H - height - 2
	a.screen.DrawTruncated(x, y, w, fmt.Sprintf("%s  · %d chars", mode, len([]rune(text))), col, p.Surface, vt.AttrBold)
	start := max(0, row-height+1)
	for i := 0; i < height; i++ {
		a.screen.DrawTruncated(x, y+i+1, w, "> "+lines[start+i], p.Text, p.Surface, 0)
	}
	if composing {
		a.screen.SetCursor(x+2+column, y+1+row-start, true)
	}
	a.screen.DrawTruncated(x, r.Y+r.H-1, w, "Target: "+a.hubTarget(t), p.Cyan, p.Surface, 0)
	return y
}
