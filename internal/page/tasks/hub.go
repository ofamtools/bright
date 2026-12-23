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

// hubGroups partitions records linked to a task into lanes/runs, panes, artifacts, and turns.
type hubGroups [4][]domain.Record

// hubMemo keeps the last hub index until a record or a live pane changes. One key press asks
// for it many times, and building it reads every record.
type hubMemo struct {
	built   bool
	version int64
	panes   string
	groups  map[string]hubGroups
}

func (m *hubMemo) of(s page.Snapshot) map[string]hubGroups {
	var panes strings.Builder
	for _, wp := range s.Workspace("") {
		fmt.Fprintln(&panes, wp.Record.ID, wp.Task, wp.Record.Props)
	}
	if v := s.Version(); !m.built || m.version != v || m.panes != panes.String() {
		*m = hubMemo{built: true, version: v, panes: panes.String(), groups: hubIndex(s)}
	}
	return m.groups
}

func hubIndex(s page.Snapshot) map[string]hubGroups {
	parents := map[string]string{}
	for _, t := range s.TaskTree() {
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
	lanes := orderLaneTree(slices.Collect(s.Records("lane")))
	runs := slices.Collect(s.Records("run"))
	for _, rs := range [][]domain.Record{lanes, runs} {
		for _, r := range rs {
			ids := append([]string{r.StringProp("taskId")}, s.TrackedTasks(r.Ref())...)
			ids = append(ids, s.LinkedTasks(r.Ref())...)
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
		for r := range s.Records(kind) {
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

func (p *Page) hubTask(s page.Snapshot) (domain.Record, bool) {
	tasks := p.visible(s)
	if len(tasks) == 0 {
		return domain.Record{}, false
	}
	return tasks[p.b.at(len(tasks))], true
}

func hubSections(g hubGroups, tab int, expanded [4]bool) hubGroups {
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
		if expanded[i] {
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

func (p *Page) hubRows(t domain.Record, s page.Snapshot) []domain.Record {
	groups := p.sections(t.ID, p.index.of(s)[t.ID], s)
	return slices.Concat(groups[:]...)
}

func (p *Page) hubFocusedSection(t domain.Record, s page.Snapshot) int {
	groups := p.sections(t.ID, p.index.of(s)[t.ID], s)
	off := 0
	for i, rs := range groups {
		if p.hubIdx >= off && p.hubIdx < off+len(rs) {
			return i
		}
		off += len(rs)
	}
	return 2
}

func (p *Page) toggleHubSectionExpand(t domain.Record, s page.Snapshot) []page.Effect {
	sec := p.hubFocusedSection(t, s)
	p.hubExpandedSec[sec] = !p.hubExpandedSec[sec]
	names := []string{"Lanes & Runs", "Agent Panes", "Artifacts & Questions", "Agent Thread"}
	state := "expanded (showing all)"
	if !p.hubExpandedSec[sec] {
		state = "collapsed (preview)"
	}
	return []page.Effect{page.Status{Text: names[sec] + " " + state}}
}

func (p *Page) activateHubRow(s page.Snapshot) []page.Effect {
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind == "task" {
		return nil
	}
	r := f.Focused
	switch r.Kind {
	case "turn":
		p.expandedTurns[r.ID] = !p.expandedTurns[r.ID]
		if p.expandedTurns[r.ID] {
			return []page.Effect{page.Status{Text: "Expanded " + r.ID + " (space/enter collapse · v open live pane)"}}
		}
		return []page.Effect{page.Status{Text: "Collapsed " + r.ID}}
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
		p.hubIdx = 0
	case "task.hub_cycle_tab":
		p.hubTab = advance(taskTabs, p.hubTab)
		p.hubIdx = 0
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

func laneStrips(s page.Snapshot) map[string][][]string {
	out := map[string][][]string{}
	if !s.Flag("ui.tasks_lane_strip", true) {
		return out
	}
	children := map[string][]domain.Record{}
	for l := range s.Records("lane") {
		parent := l.StringProp("parentId")
		children[parent] = append(children[parent], l)
	}
	runs := slices.Collect(s.Records("run"))
	for _, rs := range [][]domain.Record{children[""], runs} {
		slices.SortStableFunc(rs, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
		for _, r := range rs {
			statuses := []string{cmp.Or(r.StringProp("laneStatus"), r.StringProp("status"))}
			if r.Kind == "run" {
				for _, st := range parseStepLogs(r) {
					statuses = append(statuses, st.Status)
				}
			} else {
				sub := children[r.ID]
				slices.SortStableFunc(sub, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
				for _, l := range sub {
					statuses = append(statuses, l.StringProp("laneStatus"))
				}
			}
			seen := map[string]bool{}
			for _, id := range append([]string{r.StringProp("taskId")}, s.TrackedTasks(r.Ref())...) {
				if id != "" && !seen[id] {
					seen[id] = true
					out[id] = append(out[id], statuses)
				}
			}
		}
	}
	return out
}

func (p *Page) settleHub(r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	lay, ok := p.hubMetrics(r, t, p.pageOf(t.ID, groups, s).count(), s)
	if !ok {
		return
	}
	lines, _, rowCount, first, last := p.buildHubLines(t.ID, lay.w, lay.avail, groups, render.Palette{}, s)
	p.hubIdx = clamp(p.hubIdx, rowCount)
	if rowCount == 0 {
		first, last = 0, 0
	}
	scrollKey := fmt.Sprintf("hub:%s:%d", t.ID, p.hubTab)
	start := p.hubScrolls[scrollKey]
	if p.hubIdx == 0 && first <= 2 {
		start = 0
	} else {
		if first < start {
			start = first
		}
		if last >= start+lay.avail {
			start = min(first, last-lay.avail+1)
		}
	}
	p.hubScrolls[scrollKey] = max(0, min(start, max(0, len(lines)-lay.avail)))
}
