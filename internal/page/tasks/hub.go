package tasks

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

var (
	taskTabs   = []string{"overview", "lanes", "panes", "artifacts", "thread"}
	workViews  = []string{"all", "active", "needs_you", "done"}
	viewLabels = []string{"All", "Active", "Needs You", "Done"}
)

type stepLog struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	PaneID string `json:"paneId"`
}

func parseStepLogs(rec domain.Record) []stepLog {
	raw, ok := rec.Props["stepLogs"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []stepLog
	_ = json.Unmarshal(b, &out)
	return out
}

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
		for _, step := range parseStepLogs(r) {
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

// laneSpot is one square in a task's lane strip.
type laneSpot struct {
	status string
	own    bool
}

func (sp laneSpot) cell(root bool, pal render.Palette) (string, vt.Color) {
	if !sp.own {
		return "▪", pal.Border
	}
	switch sp.status {
	case "passed", "done", "merged":
		return "▪", pal.Emerald
	case "running", "working", "active", "waiting":
		return "▪", pal.Amber
	case "review", "gate_api":
		return "▪", pal.Cyan
	case "blocked", "failed", "cancelled":
		return "▪", pal.Rose
	default:
		if !root {
			return "▫", pal.Muted
		}
		return "▪", pal.Muted
	}
}

// laneForest is all lanes ordered in fixed (CreatedAt, ID) trees, with missing parents as
// roots and any parent cycle broken at its earliest lane.
type laneForest struct {
	roots    []domain.Record
	children map[string][]domain.Record
	tree     map[string][]domain.Record // root ID -> root and all descendants in pre-order
	rootOf   map[string]string          // lane ID -> root ID
	topSub   map[string]string          // lane ID -> direct child ID under its root ("" for root)
	ordered  []domain.Record
}

func buildLaneForest(lanes []domain.Record) laneForest {
	f := laneForest{
		children: map[string][]domain.Record{},
		tree:     map[string][]domain.Record{},
		rootOf:   map[string]string{},
		topSub:   map[string]string{},
	}
	if len(lanes) == 0 {
		return f
	}
	sorted := slices.Clone(lanes)
	slices.SortStableFunc(sorted, func(a, b domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	orderIdx := make(map[string]int, len(sorted))
	for i, l := range sorted {
		orderIdx[l.ID] = i
	}
	parent := make(map[string]string, len(sorted))
	for _, l := range sorted {
		if pid := l.StringProp("parentId"); pid != "" {
			if _, ok := orderIdx[pid]; ok {
				parent[l.ID] = pid
			}
		}
	}
	// Break parent cycles by detaching the earliest lane on each cycle.
	state := make(map[string]uint8, len(sorted))
	for _, l := range sorted {
		if state[l.ID] != 0 {
			continue
		}
		var path []string
		pos := map[string]int{}
		cur := l.ID
		for cur != "" && state[cur] == 0 {
			pos[cur] = len(path)
			path = append(path, cur)
			state[cur] = 1
			cur = parent[cur]
		}
		if cur != "" && state[cur] == 1 {
			best := cur
			for _, id := range path[pos[cur]:] {
				if orderIdx[id] < orderIdx[best] {
					best = id
				}
			}
			delete(parent, best)
		}
		for _, id := range path {
			state[id] = 2
		}
	}
	for _, l := range sorted {
		if pid := parent[l.ID]; pid != "" {
			f.children[pid] = append(f.children[pid], l)
		} else {
			f.roots = append(f.roots, l)
		}
	}
	f.ordered = make([]domain.Record, 0, len(sorted))
	for _, r := range f.roots {
		var walk func(domain.Record, string)
		walk = func(l domain.Record, subID string) {
			f.tree[r.ID] = append(f.tree[r.ID], l)
			f.ordered = append(f.ordered, l)
			f.rootOf[l.ID] = r.ID
			f.topSub[l.ID] = subID
			for _, ch := range f.children[l.ID] {
				nextSub := subID
				if nextSub == "" {
					nextSub = ch.ID
				}
				walk(ch, nextSub)
			}
		}
		walk(r, "")
	}
	return f
}

// hubGroups partitions records linked to a task into lanes/runs, panes, artifacts, and turns.
type hubGroups [4][]domain.Record

// hubMemo keeps the last hub index until a record or a live pane changes. One key press asks
// for it many times, and building it reads every record.
type hubMemo struct {
	built    bool
	version  int64
	panes    string
	groups   map[string]hubGroups
	trees    map[domain.Ref]laneTrees
	laneTab  map[string][]domain.Record
	ownLanes map[string]map[string]bool
	strips   map[string][][]laneSpot
}

func (m *hubMemo) of(s page.Snapshot) map[string]hubGroups {
	var panes strings.Builder
	for _, wp := range s.Workspace("") {
		fmt.Fprintln(&panes, wp.Record.ID, wp.Task, wp.Record.Props)
	}
	if v := s.Version(); !m.built || m.version != v || m.panes != panes.String() {
		groups, laneTab, ownLanes, strips := buildHubIndex(s)
		*m = hubMemo{
			built:    true,
			version:  v,
			panes:    panes.String(),
			groups:   groups,
			trees:    laneWorktrees(s),
			laneTab:  laneTab,
			ownLanes: ownLanes,
			strips:   strips,
		}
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

// laneStrips returns each task's lane/run chips, or nil when the strip setting is off.
func (m *hubMemo) laneStrips(s page.Snapshot) map[string][][]laneSpot {
	if !s.Flag("ui.tasks_lane_strip", true) {
		return nil
	}
	m.of(s)
	return m.strips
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

func buildHubIndex(s page.Snapshot) (map[string]hubGroups, map[string][]domain.Record, map[string]map[string]bool, map[string][][]laneSpot) {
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
	forest := buildLaneForest(slices.Collect(s.Records("lane")))
	runs := slices.Collect(s.Records("run"))
	ownLanes := map[string]map[string]bool{}
	touchedRoots := map[string]map[string]bool{}
	for _, l := range forest.ordered {
		ids := laneLinkedTasks(l, s)
		rootID := forest.rootOf[l.ID]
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
		for _, r := range forest.roots {
			if !roots[r.ID] {
				continue
			}
			tree := forest.tree[r.ID]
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
	return index, laneTab, ownLanes, buildLaneStrips(forest, runs, s)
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

func buildLaneStrips(forest laneForest, runs []domain.Record, s page.Snapshot) map[string][][]laneSpot {
	out := map[string][][]laneSpot{}
	for _, r := range forest.roots {
		type touch struct {
			allOwn bool
			ownSub map[string]bool
		}
		touched := map[string]*touch{}
		for _, l := range forest.tree[r.ID] {
			sub := forest.topSub[l.ID]
			for _, id := range laneLinkedTasks(l, s) {
				if id == "" {
					continue
				}
				t := touched[id]
				if t == nil {
					t = &touch{}
					touched[id] = t
				}
				if sub == "" {
					t.allOwn = true
				} else {
					if t.ownSub == nil {
						t.ownSub = map[string]bool{}
					}
					t.ownSub[sub] = true
				}
			}
		}
		subs := forest.children[r.ID]
		for tid, t := range touched {
			chip := make([]laneSpot, 0, 1+len(subs))
			chip = append(chip, laneSpot{status: laneStatus(r), own: t.allOwn})
			for _, sub := range subs {
				chip = append(chip, laneSpot{status: laneStatus(sub), own: t.allOwn || t.ownSub[sub.ID]})
			}
			out[tid] = append(out[tid], chip)
		}
	}
	sortedRuns := slices.Clone(runs)
	slices.SortStableFunc(sortedRuns, func(a, b domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range sortedRuns {
		steps := parseStepLogs(r)
		chip := make([]laneSpot, 0, 1+len(steps))
		chip = append(chip, laneSpot{status: laneStatus(r), own: true})
		for _, st := range steps {
			chip = append(chip, laneSpot{status: st.Status, own: true})
		}
		seen := map[string]bool{}
		for _, id := range laneLinkedTasks(r, s) {
			if id != "" && !seen[id] {
				seen[id] = true
				out[id] = append(out[id], chip)
			}
		}
	}
	return out
}
