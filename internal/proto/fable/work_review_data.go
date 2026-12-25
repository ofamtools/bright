package fable

// Code review entries: one for everything a release adds or changes, each with the way
// to the right page, the keys to press and what should happen.

type wStep struct {
	key  string // one key, or alternatives joined with "/"
	text string
}

type wReview struct {
	title   string
	release string
	feature string
	state   string // unseen, totest, works or broken
	changed string
	route   string
	look    string
	expect  string
	steps   []wStep
	task    string
	tree    string
	commit  string
	preset  string // which sandbox it gets; none when there are no keys to try
	note    string // what the reviewer said is broken
	fix     string // the task made from that note
}

func worldReviews() []*wReview {
	return []*wReview{
		{title: "Task Drawer opens over the list", release: "v0.3.74", feature: "Task page/Task drawer", state: "unseen",
			changed: "Enter on a task opens its hub as a drawer over the right part of the list, instead of a fixed split. - and + change its width.",
			route:   "g 4 opens Tasks. ui.tasks_layout must be lanes, which is the default.",
			look:    "Any task row. The list has the whole width of the page.",
			expect:  "The list never reflows: its columns stay where they were while the drawer is open, and the cursor is on the same row after esc.",
			steps: []wStep{
				{"j/k", "move to any task"},
				{"enter", "the drawer opens over the right part of the list"},
				{"+", "the drawer gets wider"},
				{"-", "and narrower again"},
				{"esc", "the drawer closes; the cursor has not moved"},
			},
			task: "Tasks page: full-width list with a Task Drawer", tree: "feat/tasks-lanes",
			commit: "feat(tasks): the hub is a drawer over the list", preset: "drawer"},
		{title: "Orange NO PROJECT badge on unassigned tasks", release: "v0.3.74", feature: "Task page/Task row/Styling", state: "unseen",
			changed: "A task without a project shows an orange NO PROJECT badge in the PROJECT column and an orange strip at the left edge.",
			route:   "g 4 opens Tasks.",
			look:    "A top-level task with no project: here it is Spike: ascii dag of lanes.",
			expect:  "Orange is used for nothing else on the page. With a project the badge becomes the project's name in its colour.",
			steps: []wStep{
				{"j", "move down to the task with the orange badge"},
				{"p", "it gets a project: badge and strip take that colour"},
				{"enter", "the drawer names the same project"},
				{"esc", "close the drawer"},
			},
			task: "Tasks page: full-width list with a Task Drawer", tree: "feat/tasks-lanes",
			commit: "feat(tasks): lanes layout with shared column edges", preset: "noproject"},
		{title: "Subtask count on the task row", release: "v0.3.74", feature: "Task page/Task row/Styling", state: "totest",
			changed: "A task with subtasks shows how many are done at the right end of its row.",
			route:   "g 4 opens Tasks.",
			look:    "A task with subtasks: the first row, Tasks page: lanes layout.",
			expect:  "The count turns green when every subtask is done.",
			steps: []wStep{
				{"j", "move to the first subtask"},
				{"j", "and to the second, which is not done"},
				{"space", "it is done: the parent says 2/2 in green"},
				{"space", "not done again: back to 1/2"},
			},
			task: "Tasks page: full-width list with a Task Drawer", tree: "feat/tasks-lanes",
			commit: "feat(tasks): lanes layout with shared column edges", preset: "bar"},
		{title: "New tasks are on Today at once", release: "v0.3.73", feature: "Task page/Task row/Queueing", state: "totest",
			changed: "Every way of creating a task marks it for Today, so it does not vanish from the Active view.",
			route:   "g 4 opens Tasks, on any view.",
			look:    "The row that o creates.",
			expect:  "The new row has a ☀ from the start and stays visible.",
			steps: []wStep{
				{"o", "a new task appears under the cursor, with a ☀"},
				{"t", "t takes it off Today"},
				{"t", "and puts it back"},
			},
			task: "Today includes every subtask of a marked task", tree: "feat/today-subtasks",
			commit: "feat(today): subtasks of a marked task are on Today too", preset: "today"},
		{title: "Subtasks of a marked task are on Today too", release: "v0.3.71", feature: "Task page/Task row/Queueing", state: "works",
			changed: "Marking a task with t puts all its subtasks on Today, with a fainter ☀. t on such a subtask names the parent and changes nothing.",
			route:   "g 4 opens Tasks.",
			look:    "A task with subtasks: the first row.",
			expect:  "Three marks appear and go together; the subtasks' marks are fainter.",
			steps: []wStep{
				{"t", "the task gets a ☀, both subtasks a fainter one"},
				{"j", "move to a subtask"},
				{"t", "the line below names the parent; nothing changes"},
				{"k", "back to the parent"},
				{"t", "all three marks go"},
			},
			task: "Today includes every subtask of a marked task", tree: "feat/today-subtasks",
			commit: "feat(today): subtasks of a marked task are on Today too", preset: "today"},
		{title: "Rows take the colour of their project", release: "v0.3.72", feature: "Panes/Styling", state: "broken",
			changed: "Panes and task rows take the colour of their project; a subtask inherits it from its parent.",
			route:   "g 4 opens Tasks; g 3 shows the same colours on panes.",
			look:    "The strip at the left edge of each row.",
			expect:  "Strip and project name always have the same colour.",
			steps: []wStep{
				{"p", "the first task moves to the next project"},
				{"j", "move to its subtask"},
				{"p", "the subtask can have its own project"},
			},
			task: "Project Colors on panes, orange NO PROJECT", tree: "feat/project-colors",
			commit: "feat(panes): panes take the color of their project", preset: "colors",
			note: "a subtask keeps the old colour after its parent moves",
			fix:  "Fix: a subtask keeps the old colour after its parent moves"},
		{title: "New panes never reuse an old pane id", release: "v0.3.70", feature: "Panes/Identity", state: "totest",
			changed: "Pane ids are random and checked against every open, closed or linked pane, so a new pane cannot take over an old one's record.",
			route:   "g 3 opens Agents. Close a pane, then spawn a new one.",
			look:    "The history of the new pane: it must be empty.",
			expect:  "The closed pane keeps its record and turns; the new one starts clean.",
			task:    "New panes never reuse an old Pane ID", tree: "fix/pane-id-reuse",
			commit: "fix(mux): pane ids are checked against every open, closed or linked pane"},
	}
}

func reviewGlyph(state string) string {
	switch state {
	case "works":
		return "✔"
	case "broken":
		return "✖"
	case "unseen":
		return "●"
	}
	return "◇"
}

func reviewTone(state string) string {
	switch state {
	case "works":
		return "emerald"
	case "broken":
		return "rose"
	case "unseen":
		return "amber"
	}
	return "cyan"
}

func reviewWord(state string) string {
	switch state {
	case "works":
		return "works"
	case "broken":
		return "broken"
	case "unseen":
		return "unseen"
	}
	return "to test"
}

// reviewRank puts what the reviewer has not seen first.
func reviewRank(state string) int {
	switch state {
	case "unseen":
		return 0
	case "totest":
		return 1
	case "broken":
		return 2
	}
	return 3
}
