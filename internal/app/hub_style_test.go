package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
)

// column is the cell where text starts in the hub's first line that has row in it.
func (u *hubUI) column(row, text string) int {
	u.t.Helper()
	for _, line := range strings.Split(u.hub(), "\n") {
		if strings.Contains(line, row) {
			if at := strings.LastIndex(line, text); at >= 0 {
				return len([]rune(line[:at]))
			}
		}
	}
	u.t.Fatalf("no row %q with %q:\n%s", row, text, u.hub())
	return -1
}

func TestHubRowsShareTheirColumns(t *testing.T) {
	for _, w := range []int{130, 200} {
		u := newHub(t, w, 40)
		u.a.ui.inspectorOpen = false
		u.task("full", "Full", "todo")
		u.add("lane", "a", map[string]any{"title": "Tiny", "laneStatus": "done", "branch": "feat/a", "taskId": "full"})
		u.add("lane", "b", map[string]any{"title": "Child", "laneStatus": "running", "branch": "feat/b", "taskId": "full", "parentId": "a"})
		u.add("lane", "c", map[string]any{"title": "Wide 日本語 " + strings.Repeat("title ", 30), "laneStatus": "cancelled", "branch": "feat/c", "taskId": "full"})
		u.press("g", "h", "l")
		if a, b := u.column("Tiny", "done"), u.column("Child", "running"); a != b || a != u.column("feat/c", "cancelled")+3 { // three wide runes
			t.Errorf("width %d: the statuses do not line up:\n%s", w, u.hub())
		}
		if a, b := u.column("Tiny", "feat/a"), u.column("Child", "feat/b"); a != b {
			t.Errorf("width %d: the branches do not line up:\n%s", w, u.hub())
		}
		if parent, child := u.column("Tiny", "Tiny"), u.column("Child", "Child"); child != parent+2 {
			t.Errorf("the child lane starts at %d, want 2 after %d", child, parent)
		}
	}
}

func TestLanesThatAreEachOthersParentStillShow(t *testing.T) {
	u := newHub(t, 200, 40)
	useTasksLayout(t, u.a, "split")
	u.task("full", "Full", "todo")
	u.add("lane", "a", map[string]any{"title": "Lane A", "laneStatus": "running", "taskId": "full", "parentId": "b"})
	u.add("lane", "b", map[string]any{"title": "Lane B", "laneStatus": "running", "taskId": "full", "parentId": "a"})
	u.wantText("overview", u.hub(), "Lane A", "Lane B")
}

func TestOverviewStartsWithWhatNeedsTheOwner(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	if strings.Contains(u.hub(), "NEEDS YOU") {
		t.Errorf("nothing needs the owner:\n%s", u.hub())
	}
	u.press("l", "j", "j")
	kept := u.focused()
	u.add("question", "ask", map[string]any{"title": "Which one?", "status": "open", "taskId": "full"})
	u.set("lane", "lane-1", "laneStatus", "review")
	u.set("turn", "turn-5", "unread", true)
	u.mux.add("waiting", "Waiting", "full", "needs_input")
	u.wantText("overview", u.hub(), "NEEDS YOU (4)", "LANES & RUNS (3/4)", "AGENT THREAD (4)")
	if u.focused() != kept {
		t.Errorf("new rows moved the focus from %s to %s", kept, u.focused())
	}

	u.press("G", "E") // all threads are in view, so nothing changes but the state of the section
	rows := u.rows()
	want := []domain.Ref{{Kind: "question", ID: "ask"}, {Kind: "lane", ID: "lane-1"}, {Kind: "pane", ID: "waiting"}, {Kind: "turn", ID: "turn-5"}}
	if len(rows) < 4 || !slices.Equal(rows[:4], want) {
		t.Errorf("rows start with %v, want %v", rows, want)
	}
	seen := map[domain.Ref]bool{}
	for _, r := range rows {
		if seen[r] {
			t.Errorf("%s is listed twice", r)
		}
		seen[r] = true
	}
}

func TestArtifactsTakeTwoLinesUntilExpanded(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("full", "Full", "todo")
	u.add("document", "doc", map[string]any{"title": "The doc", "summary": strings.Repeat("some words ", 60) + "at last", "body": "the body", "taskId": "full"})
	u.add("document", "next", map[string]any{"title": "The next", "summary": "short", "taskId": "full"})
	u.press("g", "h", "a", "l")
	u.toRow("document", "doc")
	size := func() int {
		n := 0
		for _, line := range strings.Split(u.hub(), "\n") {
			if strings.Contains(line, "▌") {
				n++
			}
		}
		return n
	}
	if n := size(); n != 2 {
		t.Errorf("a collapsed artifact takes %d lines, want 2:\n%s", n, u.hub())
	}
	u.press("space")
	u.wantText("expanded", u.hub(), "at last", "the body", "space collapse")
	u.press("space")
	if n := size(); n != 2 {
		t.Errorf("space must collapse it again:\n%s", u.hub())
	}
	u.press("enter")
	if u.a.ui.page != pageShow {
		t.Errorf("enter opened %q, want the record", u.a.ui.page)
	}
}

func TestTheOpenHubTabIsUnderlined(t *testing.T) {
	for _, w := range []int{88, 130, 200} {
		u := newHub(t, w, 40)
		u.a.ui.inspectorOpen = false
		u.fullTask()
		for key, name := range map[string]string{"o": "Overview", "l": "Lanes", "p": "Panes", "a": "Artifacts", "t": "Thread"} {
			u.press("g", "h", key)
			lines := strings.Split(u.hub(), "\n")
			ruleRow := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "━") })
			if ruleRow < 2 {
				t.Fatalf("width %d: expected blank whitespace row before %s tab bar, got ruleRow=%d:\n%s", w, name, ruleRow, u.hub())
			}
			if strings.Trim(lines[ruleRow-2], " │") != "" {
				t.Errorf("width %d: expected blank whitespace line before tabs (row %d), got %q", w, ruleRow-2, lines[ruleRow-2])
			}
			label, rule := []rune(lines[ruleRow-1]), []rune(lines[ruleRow])
			from, to := slices.Index(rule, '━'), len(rule)
			for i, r := range rule {
				if r == '━' {
					to = i + 1
				}
			}
			if from < 0 || to > len(label) || !strings.HasPrefix(string(label[from:to]), name) {
				t.Errorf("width %d: %s is not the underlined tab:\n%s", w, name, strings.Join(lines[ruleRow-1:ruleRow+1], "\n"))
			}
		}
	}
}

func TestIdleComposerIsOneLine(t *testing.T) {
	u := newHub(t, 200, 40)
	u.set("setting", "ui.tasks_active_panes_dock", "value", false)
	u.shipTask()
	last := func() []string {
		lines := strings.Split(strings.TrimRight(u.hub(), "\n"), "\n")
		return lines[len(lines)-2:]
	}
	if got := last(); !strings.Contains(got[0], "m message") || !strings.Contains(got[1], "> Message Builder (auto)…") {
		t.Errorf("idle composer = %q", got)
	}
	u.compose("half a thought")
	u.press("esc")
	u.wantText("draft", u.hub(), "NORMAL", "half a thought", "Target: Builder")

	u.press("m", "ctrl+u", "esc")
	u.set("binding", "spec.task.hub_compose", "key", "M")
	if got := last(); !strings.Contains(got[0], "M message") {
		t.Errorf("the hints do not follow the bindings: %q", got[0])
	}
}

func TestClassicHubStyle(t *testing.T) {
	u := newHub(t, 200, 60)
	useTasksLayout(t, u.a, "split")
	u.shipTask()
	u.set("setting", "ui.tasks_hub_style", "value", "classic")
	u.wantText("classic hub", u.hub(), "[Overview]", "[in_progress]", "Lanes(3)", "[running]", "∥ Render lane  review", "└ Cells", "NORMAL", "Target:")
	u.wantNoText("classic hub", u.hub(), "NEEDS YOU", "━", "> Message")
	u.set("setting", "ui.tasks_hub_style", "value", "modern")
	u.wantText("modern hub", u.hub(), "NEEDS YOU", "━", "> Message")
}

func TestFixedLaneSpotsInTaskListAndLanesTab(t *testing.T) {
	u := newHub(t, 200, 44)
	useTasksLayout(t, u.a, "split")
	u.a.ui.inspectorOpen = false
	u.task("t-root", "Root task", "in_progress")
	u.task("t-sub", "Sub task", "todo")

	u.mux.add("p-root", "RootPane", "t-root", "running")
	u.mux.add("p-a", "PaneA", "t-sub", "running")
	u.mux.add("p-b", "PaneB", "", "running")

	u.add("lane", "l-root", map[string]any{"title": "Root Lane", "laneStatus": "running", "branch": "feat/root", "paneId": "p-root", "taskId": "t-root"})
	u.add("lane", "l-a", map[string]any{"title": "Sub A", "laneStatus": "done", "branch": "feat/a", "paneId": "p-a", "parentId": "l-root", "taskId": "t-sub"})
	u.add("lane", "l-b", map[string]any{"title": "Sub B", "laneStatus": "blocked", "branch": "feat/b", "paneId": "p-b", "parentId": "l-root"})
	u.add("lane", "l-c", map[string]any{"title": "Sub C", "laneStatus": "planned", "branch": "feat/c", "parentId": "l-root"})

	// Outliner strips: root task and sub-lane task have the same 4 spots in the same order.
	out := u.outliner()
	lines := strings.Split(out, "\n")
	snap := u.term.Snapshot(nil)
	pal := u.a.ui.cache.palette
	_, leftW := u.geometry()
	stripFor := func(taskTitle string) (string, []vt.Color) {
		row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, taskTitle) })
		if row < 0 || row+1 >= len(lines) {
			t.Fatalf("row %q not found:\n%s", taskTitle, out)
		}
		cells := snap.Cells[(row+3)*snap.Cols : (row+4)*snap.Cols] // region() starts at y=2
		var marks strings.Builder
		var cols []vt.Color
		for x := 0; x < leftW-1; x++ {
			if cells[x].Rune == '▪' || cells[x].Rune == '▫' {
				marks.WriteRune(cells[x].Rune)
				cols = append(cols, cells[x].FG)
			}
		}
		return marks.String(), cols
	}
	rootMarks, rootCols := stripFor("Root task")
	subMarks, subCols := stripFor("Sub task")
	if rootMarks != "▪▪▪▫" || !slices.Equal(rootCols, []vt.Color{pal.Amber, pal.Emerald, pal.Rose, pal.Muted}) {
		t.Errorf("root strip = %q %v, want ▪▪▪▫ [Amber Emerald Rose Muted]", rootMarks, rootCols)
	}
	if subMarks != "▪▪▪▪" || !slices.Equal(subCols, []vt.Color{pal.Border, pal.Emerald, pal.Border, pal.Border}) {
		t.Errorf("sub strip = %q %v, want ▪▪▪▪ [Border Emerald Border Border]", subMarks, subCols)
	}
	if len(rootCols) != len(subCols) {
		t.Errorf("spot count differs: root=%d sub=%d", len(rootCols), len(subCols))
	}
	for _, col := range subCols {
		if col == pal.Focus {
			t.Errorf("dimmed strip must never use pal.Focus")
		}
	}
	// Task list badge counts only own lanes.
	u.wantText("root badge", lines[slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Root task") })], "⟳4")
	u.wantText("sub badge", lines[slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Sub task") })], "⟳1")

	// Select the sub-lane task: dimmed blocked Sub B must not appear in Overview or NEEDS YOU.
	u.selectTask("t-sub")
	ov := u.hub()
	u.wantText("sub overview", ov, "Lanes 1", "Sub A")
	u.wantNoText("sub overview", ov, "NEEDS YOU", "Root Lane", "Sub B", "Sub C")

	// Open Lanes tab: lists all 4 lanes in fixed order; own Sub A has its pane line, dimmed ones don't.
	u.press("g", "h", "l")
	hub := u.hub()
	u.wantText("lanes tab", hub, "Lanes 1", "Root Lane", "Sub A", "Sub B", "Sub C", "PaneA")
	u.wantNoText("dimmed extras", hub, "RootPane", "PaneB")

	// Check dimmed row colors on Sub B (blocked, dimmed -> muted glyph, title, status, branch).
	mainW, leftW := u.geometry()
	snap = u.term.Snapshot(nil)
	hubLines := strings.Split(hub, "\n")
	subBRow := slices.IndexFunc(hubLines, func(l string) bool { return strings.Contains(l, "Sub B") })
	if subBRow < 0 {
		t.Fatalf("Sub B missing from Lanes tab:\n%s", hub)
	}
	rowCells := snap.Cells[(subBRow+2)*snap.Cols+leftW : (subBRow+2)*snap.Cols+mainW]
	for _, c := range rowCells {
		if c.Rune == 0 || c.Rune == ' ' || c.Rune == '│' {
			continue
		}
		if c.FG != pal.Muted {
			t.Errorf("dimmed Sub B cell %q has FG %v, want pal.Muted %v", string(c.Rune), c.FG, pal.Muted)
		}
	}

	// All 4 rows are focusable and dimmed ones can be opened.
	u.press("l")
	wantRows := []domain.Ref{
		{Kind: "lane", ID: "l-root"},
		{Kind: "lane", ID: "l-a"},
		{Kind: "lane", ID: "l-b"},
		{Kind: "lane", ID: "l-c"},
	}
	if got := u.rows(); !slices.Equal(got, wantRows) {
		t.Fatalf("Lanes tab rows = %v, want %v", got, wantRows)
	}
	u.toRow("lane", "l-c")
	u.press("enter")
	if u.a.ui.page != pageShow {
		t.Fatalf("enter on dimmed lane opened %q, want show", u.a.ui.page)
	}
	u.press("g", "5")

	// Classic style leaves the Lanes tab as own-only.
	u.set("setting", "ui.tasks_hub_style", "value", "classic")
	u.wantText("classic lanes", u.hub(), "Sub A")
	u.wantNoText("classic lanes", u.hub(), "Root Lane", "Sub B", "Sub C")
}

func TestLaneParentCycleIsSafe(t *testing.T) {
	u := newHub(t, 160, 40)
	useTasksLayout(t, u.a, "split")
	u.task("cyc", "Cycle task", "todo")
	u.add("lane", "a", map[string]any{"title": "Lane A", "laneStatus": "running", "parentId": "b", "taskId": "cyc"})
	u.add("lane", "b", map[string]any{"title": "Lane B", "laneStatus": "done", "parentId": "a"})
	u.add("lane", "self", map[string]any{"title": "Self Lane", "laneStatus": "review", "parentId": "self", "taskId": "cyc"})
	u.add("lane", "orphan", map[string]any{"title": "Orphan Lane", "laneStatus": "planned", "parentId": "missing", "taskId": "cyc"})

	u.wantText("outliner", u.outliner(), "Cycle task", "▪")
	u.press("g", "h", "l", "l")
	u.wantText("lanes tab", u.hub(), "Lane A", "Lane B", "Self Lane", "Orphan Lane")
	if got := len(u.rows()); got != 4 {
		t.Errorf("cycle Lanes tab rows = %d, want 4", got)
	}
}
