package tasks

import (
	"cmp"
	"hash/maphash"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// hubIndex is what hangs on each task, except the turns: agents write those all the time, and
// reading everything else again for each of them is what made the page slow. See hubTurns.
type hubIndex struct {
	parents      map[string]string
	groups       map[string]hubGroups // without turns and comments
	laneTab      map[string][]domain.Record
	ownLanes     map[string]map[string]bool
	laneIdx      domain.LaneIndex
	paneTasks    map[string][]string
	paneTaskByID map[string]string
	conv         map[string]paneConvStats // only the open questions
}

// walk visits these tasks and all that they are under, each once.
func (x *hubIndex) walk(ids []string, visit func(string)) {
	seen := map[string]bool{}
	for _, id := range ids {
		for ; id != "" && !seen[id]; id = x.parents[id] {
			seen[id] = true
			visit(id)
		}
	}
}

func (x *hubIndex) lanesFor(taskID string) []domain.Record { return x.laneTab[taskID] }
func (x *hubIndex) owns(taskID, laneID string) bool        { return x.ownLanes[taskID][laneID] }
func (x *hubIndex) lanes() domain.LaneIndex                { return x.laneIdx }

func readHubIndex(s page.Snapshot) *hubIndex {
	parents := map[string]string{}
	for _, t := range s.TaskTree() {
		parents[t.ID] = t.StringProp("parentId")
	}
	x := &hubIndex{parents: parents, paneTasks: map[string][]string{}, paneTaskByID: map[string]string{}, conv: map[string]paneConvStats{}}
	index := map[string]hubGroups{}
	add := func(n int, r domain.Record, ids ...string) {
		x.walk(ids, func(id string) {
			g := index[id]
			g[n] = append(g[n], r)
			index[id] = g
		})
	}
	runTasks, paneTasks := map[string][]string{}, x.paneTasks
	forest := domain.BuildLaneForest(slices.Collect(s.Records("lane")))
	runs := slices.Collect(s.Records("run"))
	ownLanes := map[string]map[string]bool{}
	touchedRoots := map[string]map[string]bool{}
	for _, l := range forest.Ordered() {
		ids := laneLinkedTasks(l, s)
		rootID := forest.RootOf(l.ID)
		x.walk(ids, func(tid string) {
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
		x.walk(ids, func(tid string) {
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
	put := func(r domain.Record, wsTask string) {
		if _, ok := panes[r.ID]; !ok {
			order = append(order, r.ID)
		}
		panes[r.ID] = r
		tid := cmp.Or(strings.TrimSpace(wsTask), strings.TrimSpace(r.StringProp("taskId")))
		if tid != "" && x.paneTaskByID[r.ID] == "" {
			x.paneTaskByID[r.ID] = tid
		}
		paneTasks[r.ID] = append(paneTasks[r.ID], tid)
	}
	for r := range s.Records("pane") {
		put(r, "")
	}
	for _, wp := range s.Workspace("") {
		put(wp.Record, wp.Task)
	}
	for _, id := range order {
		linked := s.LinkedTasks(domain.Ref{Kind: "pane", ID: id})
		paneTasks[id] = append(paneTasks[id], linked...)
		if x.paneTaskByID[id] == "" {
			for _, tid := range linked {
				if tid = strings.TrimSpace(tid); tid != "" {
					x.paneTaskByID[id] = tid
					break
				}
			}
		}
		if x.paneTaskByID[id] == "" {
			for _, tid := range paneTasks[id] {
				if tid = strings.TrimSpace(tid); tid != "" {
					x.paneTaskByID[id] = tid
					break
				}
			}
		}
		add(1, panes[id], paneTasks[id]...)
	}
	showCodeFiles := s.Flag(domain.CodeFileInArtifactsSetting, false)
	for _, kind := range []string{"decision", "question", "document", "pr", "snippet", "link", "video"} {
		for r := range s.Records(kind) {
			if r.Kind == "document" && !showCodeFiles && domain.ShouldFileAsCodeFile(r) {
				continue
			}
			ids := append([]string{r.StringProp("taskId")}, paneTasks[r.StringProp("paneId")]...)
			ids = append(ids, s.LinkedTasks(r.Ref())...)
			if (r.Kind == "question" || r.Kind == "decision") && domain.NeedsAnswer(r) {
				if pid := strings.TrimSpace(r.StringProp("paneId")); pid != "" {
					st := x.conv[pid]
					st.openQuestions++
					x.conv[pid] = st
				}
			}
			add(2, r, append(ids, runTasks[r.StringProp("runId")]...)...)
		}
	}
	// Include any other noun (page, context, command, service, slack_message, repo, worktree, custom nouns, etc.)
	// assigned to a task so literally anything assigned to a task surfaces in the Task Hub!
	skipKind := map[string]bool{
		"task": true, "lane": true, "run": true, "pane": true, "turn": true,
		"decision": true, "question": true, "document": true, "pr": true, "snippet": true, "link": true, "video": true,
		domain.CodeFileKind: !showCodeFiles,
		"project":           true, "tag": true, "noun": true, "setting": true, "theme": true, "binding": true,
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
	x.groups, x.laneTab, x.ownLanes = index, laneTab, ownLanes
	x.laneIdx = domain.BuildLaneIndex(forest, runs, func(r domain.Record) []string { return laneLinkedTasks(r, s) })
	return x
}

// hubTurns are the turns of each task, and what they say of each pane.
type hubTurns struct {
	byTask       map[string][]domain.Record
	latest       map[string]domain.Record // by pane
	latestPrompt map[string]domain.Record // by pane
	conv         map[string]paneConvStats
	paneTaskByID map[string]string
	shape        maphash.Hash
}

var turnSeed = maphash.MakeSeed()

// turns reads the turns of the tasks in x.
func (x *hubIndex) turns(s page.Snapshot) *hubTurns {
	t := &hubTurns{byTask: map[string][]domain.Record{}, latest: map[string]domain.Record{}, latestPrompt: map[string]domain.Record{},
		conv: maps.Clone(x.conv), paneTaskByID: maps.Clone(x.paneTaskByID)}
	t.empty()
	records := slices.Collect(s.Records("turn"))
	slices.SortFunc(records, func(a, b domain.Record) int { // the order of the conversation
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range records {
		t.hear(r)
		ids := append([]string{r.StringProp("taskId")}, x.paneTasks[r.StringProp("paneId")]...)
		x.walk(append(ids, s.LinkedTasks(r.Ref())...), func(id string) { t.put(id, r) })
	}
	return t
}

// empty makes the numbers of two readings comparable.
func (t *hubTurns) empty() { t.shape.SetSeed(turnSeed) }

func (t *hubTurns) put(taskID string, r domain.Record) {
	t.byTask[taskID] = append(t.byTask[taskID], r)
	maphash.WriteComparable(&t.shape, [2]string{taskID, r.ID})
	maphash.WriteComparable(&t.shape, [2]bool{r.BoolProp("unread"), needsOwner(r)})
}

// hear counts a turn for its pane. Turns come oldest first.
func (t *hubTurns) hear(r domain.Record) {
	pid := strings.TrimSpace(r.StringProp("paneId"))
	if pid == "" {
		return
	}
	t.latest[pid] = r
	st := t.conv[pid]
	st.turns++
	// A prompt that was just sent is unread too; only an answer is a reply to read.
	// Interactive shell commands typed by the owner never count as unread agent replies.
	st.hasResponse = domain.TurnHasAnswer(r)
	if st.hasResponse && r.BoolProp("unread") && !domain.IsShellHarness(r.StringProp("harness")) {
		st.unread++
	}
	if strings.TrimSpace(r.StringProp("prompt")) != "" {
		t.latestPrompt[pid] = r
		st.hasPrompt = true
	}
	t.conv[pid] = st
	if t.paneTaskByID[pid] == "" {
		if tid := strings.TrimSpace(r.StringProp("taskId")); tid != "" {
			t.paneTaskByID[pid] = tid
		}
	}
}

// looks is a number for all that the rows of the tasks show of the turns: which there are, and
// which of them are unread. The words of an answer that is being written do not move it.
func (t *hubTurns) looks() uint64 { return t.shape.Sum64() }

func (t *hubTurns) of(paneID string) (domain.Record, bool) {
	r, ok := t.latest[paneID]
	return r, ok
}

func (t *hubTurns) prompt(paneID string) (domain.Record, bool) {
	r, ok := t.latestPrompt[paneID]
	return r, ok
}

func (t *hubTurns) stats(paneID string) paneConvStats { return t.conv[paneID] }
func (t *hubTurns) taskOf(paneID string) string       { return t.paneTaskByID[paneID] }

// under puts the turns into groups, which keep everything else that they have.
func (t *hubTurns) under(groups map[string]hubGroups) map[string]hubGroups {
	out := make(map[string]hubGroups, len(groups))
	for id, g := range groups {
		g[3] = t.byTask[id]
		out[id] = g
	}
	for id, turns := range t.byTask {
		if _, ok := out[id]; !ok {
			out[id] = hubGroups{3: turns}
		}
	}
	return out
}

// with adds the comments of each task that are not among its records yet.
func (x *hubIndex) with(turns *hubTurns, s page.Snapshot) (map[string]hubGroups, map[string]taskCommentSummary) {
	groups := turns.under(x.groups)
	comments, byTask := buildCommentIndex(s, groups)
	for id, recs := range byTask {
		g := groups[id]
		seen := make(map[domain.Ref]bool, len(g[2]))
		for _, r := range g[2] {
			seen[r.Ref()] = true
		}
		g[2] = slices.Clip(g[2]) // x keeps its own
		for _, c := range recs {
			if !seen[c.Ref()] {
				seen[c.Ref()] = true
				g[2] = append(g[2], c)
			}
		}
		groups[id] = g
	}
	return groups, comments
}
