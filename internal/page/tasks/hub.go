package tasks

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/view"
)

var (
	taskTabs   = []string{"overview", "lanes", "panes", "artifacts", "thread"}
	workViews  = []string{"all", "active", "needs_you", "done"}
	viewLabels = []string{"All", "Active", "Needs You", "Done"}
)

func (p *Page) canSplit(s page.Snapshot) bool {
	w, h, _ := s.MainSize()
	return w >= 88 && h >= 7 && s.Flag("ui.tasks_hub_split", true)
}

func (p *Page) hubFocused(s page.Snapshot) bool {
	return !p.modal && p.hubFocus && p.canSplit(s)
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
	built     bool
	version   int64
	epoch     int64
	gen       int64
	panes     string
	groups    map[string]hubGroups
	trees     map[domain.Ref]laneTrees
	laneTab   map[string][]domain.Record
	ownLanes  map[string]map[string]bool
	laneIdx   domain.LaneIndex
	viewCache view.Cache
	strips    map[string]view.Bound
}

func (m *hubMemo) of(s page.Snapshot) map[string]hubGroups {
	var panes strings.Builder
	for _, wp := range s.Workspace("") {
		fmt.Fprintln(&panes, wp.Record.ID, wp.Task, wp.Record.Props)
	}
	v, ep := s.Version(), s.Epoch()
	if !m.built || m.version != v || m.epoch != ep || m.panes != panes.String() {
		groups, laneTab, ownLanes, laneIdx := buildHubIndex(s)
		m.built = true
		m.version = v
		m.epoch = ep
		m.gen++
		m.panes = panes.String()
		m.groups = groups
		m.trees = laneWorktrees(s)
		m.laneTab = laneTab
		m.ownLanes = ownLanes
		m.laneIdx = laneIdx
		m.strips = map[string]view.Bound{}
	}
	return m.groups
}

// worktrees are the worktrees of each lane and run, as of the last call of of.
func (m *hubMemo) worktrees() map[domain.Ref]laneTrees { return m.trees }

// lanesFor returns the Lanes tab rows for taskID, as of the last call of of.
func (m *hubMemo) lanesFor(taskID string) []domain.Record { return m.laneTab[taskID] }

// ownsLane reports whether r belongs to taskID (runs are always own).
func (m *hubMemo) ownsLane(taskID string, r domain.Record) bool {
	return r.Kind != "lane" || m.ownLanes[taskID][r.ID]
}

// laneStrip returns the bound lane-square view for task t, or false when strips are off or empty.
func (m *hubMemo) laneStrip(t domain.Record, s page.Snapshot) (view.Bound, bool) {
	if !s.Flag("ui.tasks_lane_strip", true) {
		return view.Bound{}, false
	}
	m.of(s)
	if b, ok := m.strips[t.ID]; ok {
		return b, !b.Empty()
	}
	src := laneViewSource{snap: s, idx: m.laneIdx}
	b := m.viewCache.ForWithFallback(m.gen, src, t, "lanes", "", "task.lanes", domain.Facts{Page: "tasks"})
	m.strips[t.ID] = b
	return b, !b.Empty()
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

func buildHubIndex(s page.Snapshot) (map[string]hubGroups, map[string][]domain.Record, map[string]map[string]bool, domain.LaneIndex) {
	parents := map[string]string{}
	for _, t := range s.TaskTree() {
		parents[t.ID] = t.StringProp("parentId")
	}
	walkTasks := func(ids []string, visit func(string)) {
		seen := map[string]bool{}
		for _, id := range ids {
			for ; id != "" && !seen[id]; id = parents[id] {
				seen[id] = true
				visit(id)
			}
		}
	}
	index := map[string]hubGroups{}
	add := func(n int, r domain.Record, ids ...string) {
		walkTasks(ids, func(id string) {
			g := index[id]
			g[n] = append(g[n], r)
			index[id] = g
		})
	}
	runTasks, paneTasks := map[string][]string{}, map[string][]string{}
	forest := domain.BuildLaneForest(slices.Collect(s.Records("lane")))
	runs := slices.Collect(s.Records("run"))
	ownLanes := map[string]map[string]bool{}
	touchedRoots := map[string]map[string]bool{}
	for _, l := range forest.Ordered() {
		ids := laneLinkedTasks(l, s)
		rootID := forest.RootOf(l.ID)
		walkTasks(ids, func(tid string) {
			if ownLanes[tid] == nil {
				ownLanes[tid] = map[string]bool{}
				touchedRoots[tid] = map[string]bool{}
			}
			ownLanes[tid][l.ID] = true
			touchedRoots[tid][rootID] = true
		})
		runTasks[l.ID] = ids
		if id := hubPaneID(l); id != "" {
			paneTasks[id] = append(paneTasks[id], ids...)
		}
	}
	laneTab := map[string][]domain.Record{}
	for tid, roots := range touchedRoots {
		own := ownLanes[tid]
		for _, r := range forest.Roots() {
			if !roots[r.ID] {
				continue
			}
			tree := forest.Tree(r.ID)
			allOwn := own[r.ID]
			laneTab[tid] = append(laneTab[tid], tree...)
			g := index[tid]
			for _, l := range tree {
				if allOwn {
					own[l.ID] = true
				}
				if own[l.ID] {
					g[0] = append(g[0], l)
				}
			}
			index[tid] = g
		}
	}
	for _, r := range runs {
		ids := laneLinkedTasks(r, s)
		walkTasks(ids, func(tid string) {
			g := index[tid]
			g[0] = append(g[0], r)
			index[tid] = g
			laneTab[tid] = append(laneTab[tid], r)
		})
		runTasks[r.ID] = ids
		if id := hubPaneID(r); id != "" {
			paneTasks[id] = append(paneTasks[id], ids...)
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
	for r := range s.Records("pane") {
		put(r)
	}
	for _, wp := range s.Workspace("") {
		put(wp.Record)
	}
	for _, id := range order {
		paneTasks[id] = append(paneTasks[id], s.LinkedTasks(domain.Ref{Kind: "pane", ID: id})...)
		add(1, panes[id], paneTasks[id]...)
	}
	for _, kind := range []string{"question", "document", "pr", "snippet", "link", "video", "turn"} {
		records := slices.Collect(s.Records(kind))
		if kind == "turn" { // the order of the conversation
			slices.SortFunc(records, func(a, b domain.Record) int {
				return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
			})
		}
		for _, r := range records {
			ids := append([]string{r.StringProp("taskId")}, paneTasks[r.StringProp("paneId")]...)
			ids = append(ids, s.LinkedTasks(r.Ref())...)
			if r.Kind == "turn" {
				add(3, r, ids...)
			} else {
				ids = append(ids, runTasks[r.StringProp("runId")]...)
				add(2, r, ids...)
			}
		}
	}
	// Include any other noun (page, context, command, service, slack_message, repo, worktree, custom nouns, etc.)
	// assigned to a task so literally anything assigned to a task surfaces in the Task Hub!
	skipKind := map[string]bool{
		"task": true, "lane": true, "run": true, "pane": true, "turn": true,
		"question": true, "document": true, "pr": true, "snippet": true, "link": true, "video": true,
		"project": true, "tag": true, "noun": true, "setting": true, "theme": true, "binding": true,
		"mode": true, "harness": true, "profile": true, "step": true, "step_signal": true, "summary_report": true,
	}
	for _, sc := range s.Schemas() {
		if skipKind[sc.Kind] {
			continue
		}
		for _, r := range s.Find(sc.Kind, "") {
			ids := append([]string{r.StringProp("taskId")}, s.LinkedTasks(r.Ref())...)
			if pid := r.StringProp("paneId"); pid != "" {
				ids = append(ids, paneTasks[pid]...)
			}
			if rid := r.StringProp("runId"); rid != "" {
				ids = append(ids, runTasks[rid]...)
			}
			add(2, r, ids...)
		}
	}
	laneIdx := domain.BuildLaneIndex(forest, runs, func(r domain.Record) []string { return laneLinkedTasks(r, s) })
	return index, laneTab, ownLanes, laneIdx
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
	return tasks[p.b.at(len(tasks))], true
}

func (p *Page) activateHubRow(s page.Snapshot) []page.Effect {
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind == "task" {
		return nil
	}
	r := f.Focused
	switch r.Kind {
	case "turn":
		return p.toggleHubRow(r)
	case "question":
		return []page.Effect{page.Follow{Record: r, NoHistory: true}}
	default:
		if r.Kind == "lane" || r.Kind == "run" || r.Kind == "pane" {
			id := hubPaneID(r)
			if live, ok := livePaneByID(id, s); ok && live.BoolProp("alive") {
				return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
			}
		}
		return []page.Effect{page.Open{Ref: r.Ref(), NoHistory: true}}
	}
}

// expandHubRow shows all of the focused thread or artifact, or a preview again. Other rows
// have nothing to expand, so it opens them.
func (p *Page) expandHubRow(s page.Snapshot) []page.Effect {
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind == "task" {
		return nil
	}
	switch f.Focused.Kind {
	case "lane", "run", "pane":
		return p.activateHubRow(s)
	}
	return p.toggleHubRow(f.Focused)
}

func (p *Page) toggleHubRow(r domain.Record) []page.Effect {
	p.expanded[r.Ref()] = !p.expanded[r.Ref()]
	if !p.expanded[r.Ref()] {
		return []page.Effect{page.Status{Text: "Collapsed " + r.ID}}
	}
	if r.Kind == "turn" {
		return []page.Effect{page.Status{Text: "Expanded " + r.ID + " (space/enter collapse · v open live pane)"}}
	}
	return []page.Effect{page.Status{Text: "Expanded " + r.ID + " (space collapse · enter open)"}}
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
		p.view = advance(workViews, p.view)
		vis := p.visible(s)
		p.b.selectAt(p.b.at(len(vis)), len(vis))
		p.focusHubRow(0)
	case "task.hub_cycle_tab":
		p.hubTab = advance(taskTabs, p.hubTab)
		p.focusHubRow(0)
	case "task.hub_filter_threads":
		return p.filterThreads(arg, s)
	case "task.hub_filter_artifacts":
		return p.filterArtifacts(arg, s)
	case "task.hub_page":
		return p.goToPage(arg, s)
	case "task.hub_toggle_split":
		next := !s.Flag("ui.tasks_hub_split", true)
		if !next {
			p.hubFocus = false
		}
		return []page.Effect{page.Patch{
			Ref:    domain.Ref{Kind: "setting", ID: "ui.tasks_hub_split"},
			Props:  map[string]any{"value": next},
			Status: true,
		}}
	case "task.hub_compose", "task.hub_pick_target":
		t, ok := p.hubTask(s)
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
