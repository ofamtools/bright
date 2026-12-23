package app

import (
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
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
			label, rule := []rune(lines[1]), []rune(lines[2])
			from, to := slices.Index(rule, '━'), len(rule)
			for i, r := range rule {
				if r == '━' {
					to = i + 1
				}
			}
			if from < 0 || to > len(label) || !strings.HasPrefix(string(label[from:to]), name) {
				t.Errorf("width %d: %s is not the underlined tab:\n%s", w, name, strings.Join(lines[1:3], "\n"))
			}
		}
	}
}

func TestIdleComposerIsOneLine(t *testing.T) {
	u := newHub(t, 200, 40)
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
	u.shipTask()
	u.set("setting", "ui.tasks_hub_style", "value", "classic")
	u.wantText("classic hub", u.hub(), "[Overview]", "[in_progress]", "Lanes(3)", "[running]", "∥ Render lane  review", "└ Cells", "NORMAL", "Target:")
	u.wantNoText("classic hub", u.hub(), "NEEDS YOU", "━", "> Message")
	u.set("setting", "ui.tasks_hub_style", "value", "modern")
	u.wantText("modern hub", u.hub(), "NEEDS YOU", "━", "> Message")
}
