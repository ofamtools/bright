package tasks

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/view"
)

var (
	taskTabs   = []string{"overview", "lanes", "panes", "artifacts", "thread"}
	workViews  = []string{"all", "active", "needs_you", "done"}
	viewLabels = []string{"All", "Active", "Needs You", "Done"}
)

func (p *Page) canSplit(s page.Snapshot) bool {
	if !p.activeChecklistConfig(s).showHub {
		return false
	}
	w, h, _ := s.MainSize()
	if p.lanesLayout(s) {
		return p.drawerOpen && w >= minDrawerPageW && h >= 7
	}
	return w >= 88 && h >= 7 && s.Flag("ui.tasks_hub_split", true)
}

func (p *Page) hubFocused(s page.Snapshot) bool {
	return !p.modal && p.hubFocus && !p.dockFocus && p.canSplit(s)
}

func hubPaneID(r domain.Record) string {
	if r.Kind == "pane" {
		return r.ID
	}
	id := r.StringProp("paneId")
	if r.Kind == "run" {
		for _, step := range domain.ParseStepLogs(r) {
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

// laneViewSource exposes the pre-indexed LaneIndex to internal/view so binding many tasks
// never rescans the lane forest.
type laneViewSource struct {
	snap page.Snapshot
	idx  domain.LaneIndex
}

func (l laneViewSource) Records(kind string) iter.Seq[domain.Record] { return l.snap.Records(kind) }
func (l laneViewSource) Record(ref domain.Ref) (domain.Record, bool) { return l.snap.Record(ref) }
func (l laneViewSource) Find(kind, search string) []domain.Record    { return l.snap.Find(kind, search) }
func (l laneViewSource) Schemas() []domain.NounSchema                { return l.snap.Schemas() }
func (l laneViewSource) Style(kind string) (string, string)          { return l.snap.Style(kind) }
func (l laneViewSource) Label(ref domain.Ref) string                 { return l.snap.Label(ref) }
func (l laneViewSource) Projects(ref domain.Ref) []domain.Record     { return l.snap.Projects(ref) }
func (l laneViewSource) Graph(ref domain.Ref, depth int) page.Graph  { return l.snap.Graph(ref, depth) }
func (l laneViewSource) Flag(setting string, fallback bool) bool {
	return l.snap.Flag(setting, fallback)
}
func (l laneViewSource) LaneGroups(rec domain.Record) []domain.LaneGroup {
	return l.idx.Groups(rec.ID)
}

// hubGroups partitions records linked to a task into lanes/runs, panes, artifacts, and turns.
type hubGroups [4][]domain.Record

// hubMemo keeps the last hub index and bound lane strips until a record, view or live pane
// changes. One key press asks for it many times, and building it reads every record.
type hubMemo struct {
	reads         taskReads
	built         bool
	projected     bool
	index         hubIndex
	turns         hubTurns
	data          taskStamp
	turnsAt       int64
	running       projection[rowSet, bool]
	threadCount   projection[rowSet, int]
	gen           int64 // moves with everything in here
	rows          int64 // moves only with what the rows of the tasks show
	panes         string
	groups        map[string]hubGroups
	trees         map[domain.Ref]laneTrees
	viewCache     view.Cache
	strips        map[string]view.Bound
	cmdStrips     map[string]cmdStripData
	subtasks      map[string][]subtaskState
	summaryByTurn map[string]domain.Record
	summaryByPane map[string]domain.Record
	comments      map[string]taskCommentSummary
	runningPanes  map[string]bool
}

// paneConvStats is a pure methodless DTO of conversation & attention counts for one pane.
type paneConvStats struct {
	turns         int
	unread        int
	openQuestions int
	hasResponse   bool
	hasPrompt     bool
}

func paneStamp(s page.Snapshot) string {
	var panes strings.Builder
	for _, wp := range s.Workspace("") {
		fmt.Fprintf(&panes, "%s|%s|%s|%s|%t|%d\n",
			wp.Record.ID, wp.Task, wp.Record.StringProp("runStatus"),
			wp.Record.Title(), wp.Record.BoolProp("alive"), wp.Record.IntProp("waitingMessages"))
	}
	return panes.String()
}

func (m *hubMemo) of(s page.Snapshot) map[string]hubGroups {
	// Live pages exchange indexes only at Settle. Facts, keys and drawing must
	// agree on a single generation, even if a worker finished between calls.
	if m.projected || projectionHost(s) != nil {
		if m.strips == nil {
			m.strips = map[string]view.Bound{}
		}
		return m.groups
	}
	panes := paneStamp(s)
	data, turnsAt := m.stamp(s), page.Version(s, "turn")
	other := !m.built || m.data != data || m.panes != panes
	if !other && m.turnsAt == turnsAt {
		return m.groups
	}
	m.built, m.data, m.turnsAt, m.panes = true, data, turnsAt, panes
	m.gen++
	if other {
		m.index = *readHubIndex(s)
		m.trees = laneWorktrees(s)
		m.strips = map[string]view.Bound{}
		m.subtasks = subtaskStatuses(s)
		m.summaryByTurn, m.summaryByPane = buildSummaryIndex(s)
	}
	was := m.turns.looks()
	m.turns = *m.index.turns(s)
	if !other && was == m.turns.looks() {
		m.groups = m.turns.under(m.groups)
		return m.groups
	}
	m.rows++
	m.groups, m.comments = m.index.with(&m.turns, s)
	m.runningPanes = buildRunningPaneTasks(m.groups)
	m.cmdStrips = buildCmdStripIndex(s, m.groups)
	return m.groups
}

// stamp is what the page reads of the records, except the turns.
func (m *hubMemo) stamp(s page.Snapshot) taskStamp {
	if m.projected {
		return m.data
	}
	return m.reads.stamp(s)
}

func (m *hubMemo) paneConv(paneID string) paneConvStats { return m.turns.stats(paneID) }

func (m *hubMemo) latestTurn(paneID string) (domain.Record, bool) { return m.turns.of(paneID) }

func (m *hubMemo) latestPromptTurn(paneID string) (domain.Record, bool) {
	return m.turns.prompt(paneID)
}

func (m *hubMemo) taskForPane(paneID string) string { return m.turns.taskOf(paneID) }

func (m *hubMemo) summaryForTurn(turnID string) (domain.Record, bool) {
	if turnID == "" {
		return domain.Record{}, false
	}
	rep, ok := m.summaryByTurn[turnID]
	return rep, ok
}

func (m *hubMemo) summaryFor(tr domain.Record, paneTurnCount int) (domain.Record, bool) {
	turnRep, hasTurn := m.summaryByTurn[tr.ID]
	paneRep, hasPane := domain.Record{}, false
	if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
		paneRep, hasPane = m.summaryByPane[pid]
	}
	switch {
	case hasTurn && hasPane:
		tTime := cmp.Or(turnRep.UpdatedAt, turnRep.CreatedAt)
		pTime := cmp.Or(paneRep.UpdatedAt, paneRep.CreatedAt)
		if pTime.After(tTime) || (pTime.Equal(tTime) && paneTurnCount > 1) {
			return paneRep, true
		}
		return turnRep, true
	case hasTurn:
		return turnRep, true
	case hasPane:
		return paneRep, true
	default:
		return domain.Record{}, false
	}
}

func hasSummaryContent(r domain.Record) bool {
	if strings.TrimSpace(cmp.Or(r.StringProp("summary"), r.StringProp("headline"), r.StringProp("outline"), r.StringProp("body"))) != "" {
		return true
	}
	return len(domain.RecordStringSlice(r.Props["bullets"])) > 0
}

func betterSummaryReport(cand, cur domain.Record, haveCur bool) bool {
	if !haveCur {
		return true
	}
	candFailed := strings.EqualFold(cand.StringProp("status"), "failed")
	curFailed := strings.EqualFold(cur.StringProp("status"), "failed")
	if candFailed != curFailed {
		return !candFailed
	}
	ct := cmp.Or(cand.UpdatedAt, cand.CreatedAt)
	ot := cmp.Or(cur.UpdatedAt, cur.CreatedAt)
	if !ct.Equal(ot) {
		return ct.After(ot)
	}
	if cu, ou := !cand.BoolProp("read"), !cur.BoolProp("read"); cu != ou {
		return cu
	}
	return cand.ID > cur.ID
}

func buildSummaryIndex(s page.Snapshot) (byTurn, byPane map[string]domain.Record) {
	byTurn = map[string]domain.Record{}
	byPane = map[string]domain.Record{}
	for rep := range s.Records("summary_report") {
		if !hasSummaryContent(rep) {
			continue
		}
		srcKind := strings.ToLower(strings.TrimSpace(rep.StringProp("sourceKind")))
		srcID := strings.TrimSpace(rep.StringProp("sourceId"))
		targetRef := strings.TrimSpace(rep.StringProp("targetRef"))

		if tid := strings.TrimSpace(rep.StringProp("turnId")); tid != "" {
			if cur, ok := byTurn[tid]; betterSummaryReport(rep, cur, ok) {
				byTurn[tid] = rep
			}
		}
		if srcKind == "turn" && srcID != "" {
			if cur, ok := byTurn[srcID]; betterSummaryReport(rep, cur, ok) {
				byTurn[srcID] = rep
			}
		}
		if tid, ok := strings.CutPrefix(targetRef, "turn:"); ok && tid != "" {
			if cur, ok := byTurn[tid]; betterSummaryReport(rep, cur, ok) {
				byTurn[tid] = rep
			}
		}

		pid := strings.TrimSpace(rep.StringProp("paneId"))
		if pid == "" && srcKind == "pane" {
			pid = srcID
		}
		if pid == "" {
			if cut, ok := strings.CutPrefix(targetRef, "pane:"); ok {
				pid = cut
			}
		}
		if pid != "" {
			if cur, ok := byPane[pid]; betterSummaryReport(rep, cur, ok) {
				byPane[pid] = rep
			}
		}
	}
	return byTurn, byPane
}

// worktrees are the worktrees of each lane and run, as of the last call of of.
func (m *hubMemo) worktrees() map[domain.Ref]laneTrees { return m.trees }

// lanesFor returns the Lanes tab rows for taskID, as of the last call of of.
func (m *hubMemo) lanesFor(taskID string) []domain.Record { return m.index.lanesFor(taskID) }

// ownsLane reports whether r belongs to taskID (runs are always own).
func (m *hubMemo) ownsLane(taskID string, r domain.Record) bool {
	return r.Kind != "lane" || m.index.owns(taskID, r.ID)
}

// laneStrip returns the bound lane-square view for task t, or false when strips are off or empty.
func (m *hubMemo) laneStrip(t domain.Record, s page.Snapshot) (view.Bound, bool) {
	if !s.Flag("ui.tasks_lane_strip", true) {
		return view.Bound{}, false
	}
	m.of(s)
	return m.laneStripPreloaded(t, s)
}

func (m *hubMemo) laneStripPreloaded(t domain.Record, s page.Snapshot) (view.Bound, bool) {
	if b, ok := m.strips[t.ID]; ok {
		return b, !b.Empty()
	}
	src := laneViewSource{snap: s, idx: m.index.lanes()}
	b := m.viewCache.ForWithFallback(m.gen, src, t, "lanes", "", laneStripView, domain.Facts{Page: "tasks"})
	m.strips[t.ID] = b
	return b, !b.Empty()
}

// subtasksOf is the status of each direct subtask of taskID, done first.
func (m *hubMemo) subtasksOf(taskID string) []subtaskState { return m.subtasks[taskID] }

func (m *hubMemo) cmdStrip(taskID string) cmdStripData {
	return m.cmdStrips[taskID]
}

func (m *hubMemo) commentSummary(taskID string) taskCommentSummary {
	return m.comments[taskID]
}

func (m *hubMemo) hasRunningPane(taskID string) bool {
	return m.runningPanes[taskID]
}

func (m *hubMemo) anyRunningPane(tasks []domain.Record) bool {
	return m.running.read(m.rowsKey(tasks), func() bool {
		for _, t := range tasks {
			if m.runningPanes[t.ID] {
				return true
			}
		}
		return false
	})
}

// laneTrees is every worktree that a lane or run names, that its run made or that belongs to
// its task, and those of them that no other lane has a better claim to.
type laneTrees struct{ all, own []domain.Record }

func laneWorktrees(s page.Snapshot) map[domain.Ref]laneTrees {
	byID, byRun, byTask := map[string][]domain.Record{}, map[string][]domain.Record{}, map[string][]domain.Record{}
	at := map[string]int{}
	for wt := range s.Records("worktree") {
		at[wt.ID] = len(at)
		byID[wt.ID] = append(byID[wt.ID], wt)
		byRun[wt.StringProp("runId")] = append(byRun[wt.StringProp("runId")], wt)
		if id := wt.StringProp("taskId"); id != "" {
			byTask[id] = append(byTask[id], wt)
		}
	}
	rows := slices.Concat(slices.Collect(s.Records("lane")), slices.Collect(s.Records("run")))
	named, branches := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		named[r.StringProp("worktreeId")] = true
		branches[r.StringProp("branch")] = true
	}
	out := map[domain.Ref]laneTrees{}
	for _, r := range rows {
		mine := slices.Concat(byID[r.StringProp("worktreeId")], byRun[r.ID])
		trees := laneTrees{all: slices.Concat(mine, byTask[r.StringProp("taskId")]), own: mine}
		slices.SortFunc(trees.all, func(a, b domain.Record) int { return cmp.Compare(at[a.ID], at[b.ID]) })
		trees.all = slices.CompactFunc(trees.all, func(a, b domain.Record) bool { return a.ID == b.ID })
		if len(mine) == 0 {
			for _, wt := range trees.all {
				branch := wt.StringProp("branch")
				free := !named[wt.ID] && wt.StringProp("runId") == "" && (branch == "" || !branches[branch])
				if free || branch != "" && branch == r.StringProp("branch") {
					trees.own = append(trees.own, wt)
				}
			}
		}
		out[r.Ref()] = trees
	}
	return out
}

func laneLinkedTasks(r domain.Record, s page.Snapshot) []string {
	ids := append([]string{r.StringProp("taskId")}, s.TrackedTasks(r.Ref())...)
	return append(ids, s.LinkedTasks(r.Ref())...)
}

// taskViews sorts tasks into All, Active, Needs You and Done. active says what Active shows.
func taskViews(tasks []domain.Record, index map[string]hubGroups, s page.Snapshot, active func(domain.Record) bool) [4][]domain.Record {
	var views [4][]domain.Record
	views[0] = tasks
	for _, t := range tasks {
		status := t.StringProp("status")
		if isTaskTerminal(t, s) {
			views[3] = append(views[3], t)
		}
		if active(t) {
			views[1] = append(views[1], t)
		}
		g := index[t.ID]
		if status == "blocked" || status == "review" ||
			slices.ContainsFunc(g[1], needsOwner) || slices.ContainsFunc(g[2], needsOwner) || slices.ContainsFunc(g[3], needsOwner) {
			views[2] = append(views[2], t)
		}
	}
	return views
}

func (p *Page) hubTask(s page.Snapshot) (domain.Record, bool) {
	tasks := p.visible(s)
	if len(tasks) == 0 {
		return domain.Record{}, false
	}
	return tasks[p.at(len(tasks))], true
}

func (p *Page) activateHubRow(s page.Snapshot) []page.Effect {
	if p.paneFilterFocus && p.canFocusPaneFilter(s) {
		return p.filterThreads("", s)
	}
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind == "task" {
		return nil
	}
	r := f.Focused
	switch r.Kind {
	case "turn":
		return p.toggleHubRow(r, s)
	case "lane", "run", "pane":
		id := hubPaneID(r)
		if live, ok := livePaneByID(id, s); ok && live.BoolProp("alive") {
			return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
		}
	}
	return []page.Effect{page.Open{Ref: r.Ref(), NoHistory: true}}
}

func (p *Page) hubGroupOf(taskID string, ref domain.Ref, s page.Snapshot) int {
	for i, rows := range p.index.of(s)[taskID] {
		if slices.ContainsFunc(rows, func(r domain.Record) bool { return r.Ref() == ref }) {
			return i
		}
	}
	if slices.ContainsFunc(p.index.lanesFor(taskID), func(r domain.Record) bool { return r.Ref() == ref }) {
		return 0
	}
	return -1
}

// expandHubRow opens the 70x70 Card modal for pane and thread rows (clearing unread on turns),
// or expands artifact rows inline. Lane and run rows open their live pane or record.
func (p *Page) expandHubRow(s page.Snapshot) []page.Effect {
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind == "task" {
		return nil
	}
	tk, ok := p.hubTask(s)
	if !ok {
		return p.toggleHubRow(f.Focused, s)
	}
	switch p.hubGroupOf(tk.ID, f.Focused.Ref(), s) {
	case 0:
		return p.activateHubRow(s)
	case 1, 3:
		return readNow(f.Focused, page.OpenModal{Kind: "card", Record: f.Focused})
	}
	return p.toggleHubRow(f.Focused, s)
}

// readNow adds to effects that a turn is not unread any more.
func readNow(r domain.Record, effects ...page.Effect) []page.Effect {
	if r.BoolProp("unread") {
		effects = append(effects, page.Patch{Ref: r.Ref(), Props: map[string]any{"unread": false}})
	}
	return effects
}

func (p *Page) toggleHubRow(r domain.Record, s page.Snapshot) []page.Effect {
	open := !p.expanded[r.Ref()]
	p.expanded[r.Ref()] = open
	actKey := page.CommandKey(s, "tasks", "hub_activate", 0, "enter")
	expKey := page.CommandKey(s, "tasks", "hub_expand", 0, "space")
	switch {
	case r.Kind == "turn" && open:
		hints := page.JoinHints(
			page.Hint("summary", actKey),
			page.Hint("big card", expKey),
			page.Hint("open live pane", page.ActionKeyIn(s, "turn.open_pane", "minor.turn", "v")),
		)
		return readNow(r, page.Status{Text: "Card view -> Turns (" + hints + ")"})
	case r.Kind == "turn":
		return []page.Effect{page.Status{Text: "Card view -> Summary"}}
	case open:
		hints := page.JoinHints(page.Hint("collapse", expKey), page.Hint("open", actKey))
		return []page.Effect{page.Status{Text: "Expanded " + r.ID + " (" + hints + ")"}}
	}
	return []page.Effect{page.Status{Text: "Collapsed " + r.ID}}
}

func (p *Page) hubAction(id, arg string, s page.Snapshot) []page.Effect {
	advance := func(options []string, pos int) int {
		if i := slices.Index(options, arg); i >= 0 {
			return i
		}
		return cycle(pos, 1, len(options))
	}
	switch id {
	case "task.hub_cycle_view":
		return p.cycleTaskView(arg, s)
	case "task.hub_cycle_today_view":
		return p.cycleTodayView(arg, s)
	case "task.hub_cycle_tab":
		p.openDrawer(s)
		p.hubTab = advance(taskTabs, p.hubTab)
		p.paneFilterFocus = false
		p.focusHubRow(0)
	case "task.hub_cycle_lane_scope":
		return p.cycleLaneGrouping(arg, s)
	case "task.hub_cycle_tag":
		return p.cycleLaneTag(arg, s)
	case "task.hub_custom_view":
		return p.customTagViewAction(arg, s)
	case "task.hub_create_tag_view":
		return p.createTagViewAction(arg, s)
	case "task.hub_filter_threads":
		return p.filterThreads(arg, s)
	case "task.hub_filter_artifacts":
		return p.filterArtifacts(arg, s)
	case "task.hub_page":
		return p.goToPage(arg, s)
	case "task.hub_toggle_split":
		if p.lanesLayout(s) {
			if p.drawerOpen {
				p.closeDrawer()
				return []page.Effect{page.Status{Text: "Closed the task drawer"}}
			}
			p.openDrawer(s)
			return []page.Effect{page.Status{Text: "Opened the task drawer"}}
		}
		next := !s.Flag("ui.tasks_hub_split", true)
		if !next {
			p.hubFocus = false
		}
		return []page.Effect{page.Patch{
			Ref:    domain.Ref{Kind: "setting", ID: "ui.tasks_hub_split"},
			Props:  map[string]any{"value": next},
			Status: true,
		}}
	case "task.hub_toggle_dock":
		next := !s.Flag("ui.tasks_active_panes_dock", true)
		if !next {
			p.dockFocus = false
		}
		return []page.Effect{page.Patch{
			Ref:    domain.Ref{Kind: "setting", ID: "ui.tasks_active_panes_dock"},
			Props:  map[string]any{"value": next},
			Status: true,
		}}
	case "task.hub_compose", "task.hub_pick_target":
		t, ok := p.hubTask(s)
		if ok {
			p.openDrawer(s)
		}
		if !ok || !p.canSplit(s) {
			w, _, fullW := s.MainSize()
			if ok && w < fullW && fullW >= 88 && s.Flag("ui.tasks_hub_split", true) {
				return []page.Effect{page.Status{Text: "Hub needs space — press I to toggle Inspector (or widen terminal)"}}
			}
			return []page.Effect{page.Status{Text: "Select a task and open the hub (g H, 88 columns)"}}
		}
		if id == "task.hub_pick_target" {
			if arg != "" {
				p.hubTargets[t.ID] = arg
				return nil
			}
			return []page.Effect{p.pickHubTarget(t, s)}
		}
		p.composing = t.ID
		p.hubFocus = true
		p.paneFilterFocus = false
		p.hubBuf.Set(p.hubDrafts[t.ID])
		p.hubHistoryIdx = len(p.hubHistory)
		return []page.Effect{page.Mode{Insert: true}}
	}
	return nil
}

func defaultHarness(s page.Snapshot) string {
	for rec := range s.Records("setting") {
		if rec.ID == "agent.default_harness" {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func livePaneByID(id string, s page.Snapshot) (domain.Record, bool) {
	if id == "" {
		return domain.Record{}, false
	}
	for rec := range s.LivePanes() {
		if rec.ID == id {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (p *Page) hubTarget(t domain.Record, s page.Snapshot) string {
	target := p.hubTargets[t.ID]
	if target != "" && target != "__new__" {
		if lp, ok := livePaneByID(target, s); ok && lp.BoolProp("alive") {
			return lp.StringProp("title")
		}
		return target + " (exited)"
	}
	label := "New " + cmp.Or(t.StringProp("harness"), defaultHarness(s)) + " pane"
	if target != "" {
		return label
	}
	ids := map[string]bool{t.ID: true}
	for _, child := range s.TaskTree() {
		if ids[child.StringProp("parentId")] {
			ids[child.ID] = true
		}
	}
	wsTask := map[string]string{}
	for _, wp := range s.Workspace("") {
		wsTask[wp.Record.ID] = wp.Task
	}
	var best domain.Record
	bestTask := ""
	for lp := range s.LivePanes() {
		if !lp.BoolProp("alive") {
			continue
		}
		tid := cmp.Or(wsTask[lp.ID], lp.StringProp("taskId"))
		if !ids[tid] {
			for _, linked := range s.LinkedTasks(domain.Ref{Kind: "pane", ID: lp.ID}) {
				if ids[linked] {
					tid = linked
					if linked == t.ID {
						break
					}
				}
			}
		}
		if !ids[tid] {
			continue
		}
		direct, own := tid == t.ID, bestTask == t.ID
		newer := cmp.Or(lp.UpdatedAt, lp.CreatedAt).After(cmp.Or(best.UpdatedAt, best.CreatedAt))
		if best.ID == "" || direct && !own || direct == own && newer {
			best = lp
			bestTask = tid
		}
	}
	if best.ID != "" {
		label = s.PaneTitle(best.ID)
	}
	return label + " (auto)"
}

func (p *Page) pickHubTarget(t domain.Record, s page.Snapshot) page.Pick {
	linked := map[string]bool{}
	for _, pane := range p.index.of(s)[t.ID][1] {
		linked[pane.ID] = true
	}
	var items, other []page.Choice
	for _, wp := range s.Workspace("") {
		rec := wp.Record
		if !rec.BoolProp("alive") {
			continue
		}
		detail := s.TaskTitle(wp.Task)
		if detail == "" {
			detail = rec.StringProp("harness")
		}
		st := rec.StringProp("runStatus")
		it := page.Choice{ID: rec.ID, Label: rec.StringProp("title"), Badge: st, Detail: detail, Color: st}
		if linked[rec.ID] {
			it.Badge = "TASK " + st
			items = append(items, it)
		} else {
			other = append(other, it)
		}
	}
	items = append(items, page.Choice{
		ID:     "__new__",
		Label:  "New " + cmp.Or(t.StringProp("harness"), defaultHarness(s)) + " pane",
		Detail: "Spawn fresh session",
	})
	return page.Pick{
		Title:   "Target for " + t.Title(),
		Hint:    "Choose an agent or type title to spawn & target",
		Choices: append(items, other...),
		Create:  "pane",
		Arg:     "set_target:" + t.ID,
	}
}

func (p *Page) hubHistoryStep(delta int) {
	if p.hubHistoryIdx == len(p.hubHistory) {
		p.hubScratch = p.hubBuf.String()
	}
	p.hubHistoryIdx = clamp(p.hubHistoryIdx+delta, len(p.hubHistory)+1)
	text := p.hubScratch
	if p.hubHistoryIdx < len(p.hubHistory) {
		text = p.hubHistory[p.hubHistoryIdx]
	}
	p.hubBuf.Set(text)
}

func (p *Page) stopHubInput() []page.Effect {
	if p.composing != "" {
		p.hubDrafts[p.composing] = p.hubBuf.String()
	}
	p.composing = ""
	p.hubBuf.ClampNormal()
	return []page.Effect{page.Mode{Insert: false}}
}

func (p *Page) sendHubPrompt() []page.Effect {
	id, text := p.composing, p.hubBuf.String()
	if strings.TrimSpace(text) == "" {
		return []page.Effect{page.Status{Text: "Type a prompt before sending (esc to cancel)"}}
	}
	args := map[string]any{"id": id, "text": text}
	if target := p.hubTargets[id]; target == "__new__" {
		args["spawnNew"] = true
	} else if target != "" {
		args["paneId"] = target
	}
	p.sentTaskID, p.sentText = id, text
	effects := p.stopHubInput()
	return append(effects, page.Run{Action: "task.send_prompt", Args: args})
}
