package fable

import "strings"

// A fake copy of Bright's own work: its repos, worktrees, tasks, lanes and panes.
// Every row is plain data; newWorld returns a fresh copy.

type wCommit struct {
	title string
	mins  int
	add   int
	del   int
}

type wFile struct {
	path  string
	state string // modified, added, deleted
	add   int
	del   int
}

type wTree struct {
	branch  string
	repo    string
	path    string
	task    string // title of its task, or none
	feature string
	lanes   []string // titles of its lanes
	pane    string   // the pane working in it now, or none
	ahead   int
	behind  int
	done    bool
	doneAgo int
	doneBy  string
	merged  bool
	mergAgo int
	into    string // the branch it was merged into
	release string // the release that carries it
	onDisk  bool
	commits []wCommit
	files   []wFile // uncommitted changes
}

type wRelease struct {
	tag   string
	title string
	mins  int
}

type wRepo struct {
	name     string
	path     string
	project  string
	branch   string // the default branch
	remote   string
	synced   int
	releases []wRelease
}

type wProject struct {
	name string
	tone string
}

type wTask struct {
	title   string
	status  string
	project string
	feature string
}

type wLane struct {
	title  string
	status string
	task   string
	tree   string
}

type wPane struct {
	name    string
	harness string
	state   string
	tree    string
	doing   string
	mins    int
}

type world struct {
	projects []wProject
	repos    []*wRepo
	trees    []*wTree
	tasks    []*wTask
	lanes    []*wLane
	panes    []*wPane
	reviews  []*wReview
	features []*wFeature
	actions  []*wAction
	arts     []*wArtifact
}

func newWorld() *world {
	w := &world{
		projects: []wProject{{"Bright", "violet"}, {"Ochazuke", "emerald"}, {"Hub", "sky"}},
		repos: []*wRepo{
			{"gemini-neon", "~/proj/bright/gemini-neon", "Bright", "main", "ofamtools/bright", 4, []wRelease{
				{"v0.3.74", "New Tasks page: a full-width list with a Task Drawer", 95},
				{"v0.3.73", "Auto-assign Today Mode on every task create", 310},
				{"v0.3.72", "Project Colors on panes, and an orange NO PROJECT warning", 1480},
				{"v0.3.71", "Today includes every subtask of a marked task", 1630},
				{"v0.3.70", "New panes never reuse an old Pane ID", 1790},
			}},
			{"ochazuke", "~/proj/ochazuke", "Ochazuke", "main", "unixsuperhero/ochazuke", 38, []wRelease{
				{"v0.9.4", "Overlay trait traps focus and isolates bindings", 2900},
				{"v0.9.3", "Binding rows are atomic: no Func rows", 7300},
			}},
			{"hub", "~/hub", "Hub", "main", "", 0, nil},
		},
		tasks: []*wTask{
			{"Tasks page: full-width list with a Task Drawer", "done", "Bright", "Task page/Task drawer"},
			{"Tailored pages for worktrees, repos and code review", "in_progress", "Bright", "Prototypes/Work pages"},
			{"Repo and Worktree nouns in the store", "review", "Bright", "Worktrees/Done and merged"},
			{"New panes never reuse an old Pane ID", "done", "Bright", "Panes/Identity"},
			{"Project Colors on panes, orange NO PROJECT", "done", "Bright", "Panes/Styling"},
			{"Today includes every subtask of a marked task", "done", "Bright", "Task page/Task row/Queueing"},
			{"Binding Sandbox: live key inspector", "done", "Bright", "Keys/Binding sandbox"},
			{"Bindings list on every show page", "todo", "Bright", "Task page/Task row/Bindings"},
			{"Relation chips on the task row", "todo", "Bright", "Task page/Task row/Relations"},
			{"Universal drawer trait", "in_progress", "Ochazuke", "Task page/Task drawer"},
			{"Overlay keeps focus after a resize", "review", "Ochazuke", "Keys"},
			{"Noun experiences design showcase", "review", "Hub", "Prototypes"},
		},
	}
	w.trees = worldTrees()
	w.lanes = []*wLane{
		{"Lanes layout and column edges", "done", w.tasks[0].title, "feat/tasks-lanes"},
		{"Task Drawer over the list", "done", w.tasks[0].title, "feat/tasks-lanes"},
		{"Orange NO PROJECT badge", "done", w.tasks[0].title, "feat/tasks-lanes"},
		{"Worktree and repo pages", "running", w.tasks[1].title, "proto/work-pages"},
		{"Code review page and sandbox", "running", w.tasks[1].title, "proto/work-pages"},
		{"Features tag tree", "planned", w.tasks[1].title, "proto/work-pages"},
		{"Worktree noun: done and merged props", "review", w.tasks[2].title, "feat/store-worktree-nouns"},
		{"Repo noun and manifest handoff", "done", w.tasks[2].title, "feat/store-worktree-nouns"},
		{"Unique pane ids", "merged", w.tasks[3].title, "fix/pane-id-reuse"},
		{"Pane colours from the project", "merged", w.tasks[4].title, "feat/project-colors"},
		{"Subtasks inherit Today", "merged", w.tasks[5].title, "feat/today-subtasks"},
		{"Key inspector page", "merged", w.tasks[6].title, "feat/binding-sandbox"},
		{"Drawer as an overlay trait", "running", w.tasks[9].title, "feat/drawer-trait"},
		{"Story: drawer keeps the list columns", "planned", w.tasks[9].title, "feat/drawer-trait"},
		{"Refocus after resize", "review", w.tasks[10].title, "fix/modal-trap"},
		{"Showcase HTML and noun matrix", "review", w.tasks[11].title, "docs/noun-experiences"},
	}
	w.panes = []*wPane{
		{"work-pages", "claude · opus", "working", "proto/work-pages", "drawing the worktree drawer", 41},
		{"store-nouns", "codex", "needs_input", "feat/store-worktree-nouns", "merge into main now, or wait for review?", 12},
		{"drawer-trait", "claude · fable", "working", "feat/drawer-trait", "writing the o-story for the drawer", 73},
		{"showcase", "agy · neon", "idle", "docs/noun-experiences", "waiting for the owner's review", 260},
	}
	w.reviews = worldReviews()
	w.features = worldFeatures()
	w.actions = worldActions(w)
	w.arts = worldArtifacts()
	return w
}

func worldTrees() []*wTree {
	return []*wTree{
		{branch: "proto/work-pages", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-work-pages",
			task: "Tailored pages for worktrees, repos and code review", feature: "Prototypes/Work pages",
			pane: "work-pages", ahead: 6, onDisk: true,
			commits: []wCommit{
				{"proto: Work pages section leads the Prototypes page", 18, 212, 31},
				{"proto(work): worktrees list with a drawer", 64, 540, 0},
				{"proto(work): worktree show page with two toggles", 97, 388, 12},
				{"proto(work): repos list and repo page", 140, 301, 4},
				{"proto(work): bindings panel with a resolve trace", 205, 466, 0},
				{"proto(work): fake world of Bright's own work", 260, 340, 0},
			},
			files: []wFile{
				{"internal/proto/fable/work_review.go", "modified", 148, 22},
				{"internal/proto/fable/work_sandbox.go", "added", 231, 0},
				{"internal/proto/fable/work_features.go", "added", 187, 0},
				{"internal/proto/fable/work_test.go", "modified", 41, 3},
			}},
		{branch: "feat/store-worktree-nouns", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-store-nouns",
			task: "Repo and Worktree nouns in the store", feature: "Worktrees/Done and merged",
			pane: "store-nouns", ahead: 9, behind: 2, done: true, doneAgo: 48, doneBy: "store-nouns", onDisk: true,
			commits: []wCommit{
				{"store: worktree gets done and merged props", 52, 164, 20},
				{"store: seed repo and worktree nouns", 120, 412, 0},
				{"dispatch: worktree.mark_done and worktree.mark_merged", 170, 233, 8},
				{"daemon: record the worktree of every pane", 300, 96, 14},
			}},
		{branch: "feat/tasks-lanes", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-tasks-lanes",
			task: "Tasks page: full-width list with a Task Drawer", feature: "Task page/Task drawer",
			done: true, doneAgo: 180, doneBy: "tasks-lanes", merged: true, mergAgo: 110, into: "main", release: "v0.3.74", onDisk: true,
			commits: []wCommit{
				{"feat(tasks): lanes layout with shared column edges", 200, 620, 140},
				{"feat(tasks): the hub is a drawer over the list", 260, 410, 95},
				{"fix(tasks): lanes rows leave room for the inherited Today marker", 150, 22, 6},
				{"test(tasks): run the hub contract tests under the split layout", 130, 60, 12},
			}},
		{branch: "feat/project-colors", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-project-colors",
			task: "Project Colors on panes, orange NO PROJECT", feature: "Panes/Styling",
			done: true, doneAgo: 1600, doneBy: "colors", merged: true, mergAgo: 1500, into: "main", release: "v0.3.72", onDisk: true,
			commits: []wCommit{
				{"feat(panes): panes take the color of their project", 1620, 280, 41},
				{"feat(render): NoProject orange for unassigned records", 1650, 64, 9},
			}},
		{branch: "feat/today-subtasks", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-today",
			task: "Today includes every subtask of a marked task", feature: "Task page/Task row/Queueing",
			done: true, doneAgo: 1700, doneBy: "today", merged: true, mergAgo: 1640, into: "main", release: "v0.3.71", onDisk: false,
			commits: []wCommit{{"feat(today): subtasks of a marked task are on Today too", 1710, 190, 22}}},
		{branch: "fix/pane-id-reuse", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-pane-id",
			task: "New panes never reuse an old Pane ID", feature: "Panes/Identity",
			done: true, doneAgo: 1850, doneBy: "pane-id", merged: true, mergAgo: 1800, into: "main", release: "v0.3.70", onDisk: true,
			commits: []wCommit{{"fix(mux): pane ids are checked against every open, closed or linked pane", 1860, 88, 17}}},
		{branch: "feat/binding-sandbox", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-sandbox",
			task: "Binding Sandbox: live key inspector", feature: "Keys/Binding sandbox",
			done: true, doneAgo: 2200, doneBy: "sandbox", merged: true, mergAgo: 2100, into: "main", release: "v0.3.66", onDisk: false,
			commits: []wCommit{{"feat(sandbox): live key and hex inspector with pickers", 2210, 474, 0}}},
		{branch: "spike/dag-node", repo: "gemini-neon", path: "~/proj/bright/gemini-neon-dag",
			ahead: 2, onDisk: true,
			commits: []wCommit{{"spike: ascii dag of lanes", 4300, 210, 0}, {"spike: dag node widths", 4200, 74, 30}},
			files: []wFile{
				{"internal/render/dag.go", "modified", 96, 40},
				{"internal/render/dag_test.go", "added", 58, 0},
				{"docs/designs/dag-design.html", "added", 310, 0},
			}},
		{branch: "feat/drawer-trait", repo: "ochazuke", path: "~/proj/ochazuke/.worktrees/drawer-trait",
			task: "Universal drawer trait", feature: "Task page/Task drawer",
			pane: "drawer-trait", ahead: 4, onDisk: true,
			commits: []wCommit{
				{"trait: drawer is an overlay with a width setting", 80, 240, 12},
				{"story: drawer keeps the list columns", 140, 66, 0},
				{"trait: -/+ resize verbs", 200, 91, 3},
				{"docs: drawer trait design", 420, 180, 0},
			},
			files: []wFile{{"trait/drawer.go", "modified", 34, 8}, {"cmd/o-story/stories/drawer.json", "added", 41, 0}}},
		{branch: "fix/modal-trap", repo: "ochazuke", path: "~/proj/ochazuke/.worktrees/modal-trap",
			task: "Overlay keeps focus after a resize", feature: "Keys",
			ahead: 1, behind: 2, done: true, doneAgo: 600, doneBy: "modal-trap", onDisk: true,
			commits: []wCommit{{"fix(overlay): refocus the trapped node after a resize", 610, 28, 9}}},
		{branch: "docs/noun-experiences", repo: "hub", path: "~/hub/.worktrees/noun-experiences",
			task: "Noun experiences design showcase", feature: "Prototypes",
			pane: "showcase", ahead: 3, done: true, doneAgo: 270, doneBy: "showcase", onDisk: true,
			commits: []wCommit{
				{"docs: 12 flagship noun mockups", 280, 2100, 0},
				{"docs: 57-noun route matrix", 400, 640, 0},
				{"docs: owner TUI philosophy cards", 520, 310, 0},
			},
			files: []wFile{{"animations/mtm-page-mockups/showcase.html", "modified", 22, 5}}},
		{branch: "chore/instructions-parity", repo: "hub", path: "~/hub/.worktrees/parity",
			ahead: 1, onDisk: true,
			commits: []wCommit{{"ai: one AGENTS.md source for Claude and Codex", 8800, 40, 38}}},
	}
}

func treeOf(w *world, branch string) *wTree {
	for _, t := range w.trees {
		if t.branch == branch {
			return t
		}
	}
	return nil
}

func repoOf(w *world, name string) *wRepo {
	for _, r := range w.repos {
		if r.name == name {
			return r
		}
	}
	return nil
}

func taskOf(w *world, title string) *wTask {
	for _, t := range w.tasks {
		if t.title == title {
			return t
		}
	}
	return nil
}

func paneOf(w *world, name string) *wPane {
	for _, p := range w.panes {
		if p.name == name {
			return p
		}
	}
	return nil
}

func lanesOfTree(w *world, branch string) []*wLane {
	var out []*wLane
	for _, l := range w.lanes {
		if l.tree == branch {
			out = append(out, l)
		}
	}
	return out
}

func laneStates(w *world, branch string) []string {
	var out []string
	for _, l := range lanesOfTree(w, branch) {
		out = append(out, l.status)
	}
	return out
}

func treesOfRepo(w *world, repo string) []*wTree {
	var out []*wTree
	for _, t := range w.trees {
		if t.repo == repo {
			out = append(out, t)
		}
	}
	return out
}

// projectTone is the colour name of a project; no project is orange.
func projectTone(w *world, name string) string {
	for _, p := range w.projects {
		if p.name == name {
			return p.tone
		}
	}
	return "none"
}

// treeProject is the project a worktree belongs to: its task's, or none without a task.
func treeProject(w *world, t *wTree) string {
	if task := taskOf(w, t.task); task != nil {
		return task.project
	}
	return ""
}

// treeState sorts a worktree into one bucket for bars and filters.
func treeState(t *wTree) string {
	switch {
	case t.merged && t.onDisk:
		return "merged"
	case t.merged:
		return "closed"
	case t.done:
		return "review"
	case t.pane != "":
		return "working"
	}
	return "todo"
}

// treeNext is the next useful thing to do with a worktree, and the key word for it.
func treeNext(t *wTree) (verb, why string) {
	switch {
	case !t.onDisk:
		return "", "Nothing left to do: merged and removed from disk."
	case t.merged:
		return "Remove from disk", "It is merged into " + t.into + " and still takes room on disk."
	case len(t.files) > 0 && t.done:
		return "Commit the changes", plural(len(t.files), "file") + " changed after the work was marked done."
	case t.done:
		return "Merge into " + defaultInto(t), "The work is done and " + plural(t.ahead, "commit") + " wait on the branch."
	case len(t.files) > 0:
		return "Commit the changes", plural(len(t.files), "file") + " not committed yet."
	case t.task == "":
		return "Link a task", "Nothing says what this worktree is for."
	}
	return "Mark the work done", "Everything is committed; say so when the work is finished."
}

func defaultInto(t *wTree) string {
	if t.into != "" {
		return t.into
	}
	return "main"
}

// doNext carries out treeNext on the fake world and says what happened.
func doNext(w *world, t *wTree) string {
	verb, _ := treeNext(t)
	switch {
	case verb == "":
		return "Nothing to do"
	case strings.HasPrefix(verb, "Remove"):
		t.onDisk, t.pane = false, ""
		return "Removed " + t.path
	case strings.HasPrefix(verb, "Commit"):
		n := len(t.files)
		t.commits = append([]wCommit{{title: "wip: " + plural(n, "file"), add: 40 * n, del: 6 * n}}, t.commits...)
		t.files, t.ahead = nil, t.ahead+1
		return "Committed " + plural(n, "file")
	case strings.HasPrefix(verb, "Merge"):
		setMerged(w, t, true)
		return "Merged " + t.branch + " into " + t.into
	case strings.HasPrefix(verb, "Link"):
		t.task = w.tasks[8].title
		return "Linked to the task " + t.task
	}
	setDone(t, true)
	return "Marked " + t.branch + " done"
}

func setDone(t *wTree, on bool) {
	t.done, t.doneAgo = on, 0
	if on && t.doneBy == "" {
		t.doneBy = "you"
	}
}

func setMerged(w *world, t *wTree, on bool) {
	t.merged, t.mergAgo = on, 0
	if !on {
		t.release = ""
		return
	}
	t.into, t.ahead, t.behind, t.release = defaultInto(t), 0, 0, "next release"
	if r := repoOf(w, t.repo); r != nil {
		t.into = r.branch
	}
}

func shortPath(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}
