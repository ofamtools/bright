package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
)

// pagedHub opens a tab of a task with 23 threads from two panes and 12 documents, 2 questions and a PR.
func pagedHub(t *testing.T, tab string) *hubUI {
	u := newHub(t, 200, 60)
	u.task("full", "Full", "todo")
	u.mux.add("pane-a", "Alpha", "full", "idle")
	u.mux.add("pane-b", "Beta", "full", "idle")
	for i := 1; i <= 23; i++ {
		pane := "pane-a"
		if i%4 == 0 {
			pane = "pane-b"
		}
		u.add("turn", fmt.Sprintf("turn-%02d", i), map[string]any{"prompt": fmt.Sprintf("ASK-%02d", i), "response": "ok", "taskId": "full", "paneId": pane})
	}
	for i := 1; i <= 12; i++ {
		u.add("document", fmt.Sprintf("doc-%02d", i), map[string]any{"title": fmt.Sprintf("Doc %02d", i), "taskId": "full"})
	}
	u.add("question", "q-1", map[string]any{"title": "Which one?", "status": "open", "taskId": "full"})
	u.add("question", "q-2", map[string]any{"title": "And then?", "status": "open", "taskId": "full"})
	u.add("pr", "pr-1", map[string]any{"title": "The PR", "taskId": "full"})
	u.selectTask("full")
	u.press("l")
	u.a.hubAction("task.hub_cycle_tab", map[string]any{"tab": tab})
	return u
}

func (u *hubUI) wantRows(kind string, want ...int) {
	u.t.Helper()
	var got []string
	for _, r := range u.rows() {
		got = append(got, r.ID)
	}
	var ids []string
	for _, n := range want {
		ids = append(ids, fmt.Sprintf("%s-%02d", kind, n))
	}
	if !slices.Equal(got, ids) {
		u.t.Errorf("rows = %v, want %v\n%s", got, ids, u.hub())
	}
}

func span(from, to int) (out []int) {
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func TestThreadsArePagedBelowThePinnedOnes(t *testing.T) {
	u := pagedHub(t, "thread")
	u.wantRows("turn", span(14, 23)...)
	u.wantText("pager", u.hub(), "< Prev", "= Page 1 of 3 · 1–10 of 23", "Next >")

	u.press(">", ">")
	u.wantRows("turn", span(1, 3)...)
	u.press("g", "g", "P")
	if !u.get("turn", "turn-01").BoolProp("pinned") {
		t.Fatalf("P did not pin the thread: %v %q", u.focused(), u.a.ui.statusMsg)
	}
	u.press("<", "<")
	u.wantRows("turn", append([]int{1}, span(14, 23)...)...)
	u.press("g", "g")
	u.wantText("pinned", u.hub(), "PINNED (1)", "THREADS (22)")

	u.set("setting", "ui.tasks_hub_page_size", "value", 0)
	u.wantRows("turn", span(1, 23)...)
	if strings.Contains(u.hub(), "Next >") {
		t.Error("a page size of 0 must show every thread without a pager")
	}
}

func TestTypingAPageNumberOpensIt(t *testing.T) {
	u := pagedHub(t, "thread")
	u.press("=", "x", "9", "enter")
	if !u.a.ui.statusIsErr || !strings.Contains(u.a.ui.statusMsg, "1 to 3") {
		t.Errorf("page 9 of 3: status %q", u.a.ui.statusMsg)
	}
	u.wantText("box", u.hub(), "Page", "9", "of 3")
	u.press("backspace", "3", "enter")
	u.wantRows("turn", span(1, 3)...)
	u.press("=", "1", "esc")
	u.wantRows("turn", span(1, 3)...)
	if mode := u.a.currentFacts().MajorMode; mode != "normal" {
		t.Errorf("esc left the mode %q", mode)
	}
}

func TestThreadsFilterByPanes(t *testing.T) {
	u := pagedHub(t, "thread")
	u.press("f")
	u.wantText("dropdown", strings.Join(frameRows(u.a), "\n"), "[✓] All Panes", "[ ] Alpha", "[ ] Beta")
	u.press("b", "e", "t", "a", "enter")
	u.wantRows("turn", 4, 8, 12, 16, 20)
	u.wantText("filter", u.hub(), "[Beta ▾]")

	u.press("f", "a", "l", "p", "h", "a", "tab", "enter")
	u.wantText("both panes", u.hub(), "Alpha, Beta", "1–10 of 23")

	u.press("f", "tab", "enter") // the first choice is All Panes
	u.wantText("no filter", u.hub(), "[All Panes ▾]")
}

func TestArtifactsSplitByType(t *testing.T) {
	u := pagedHub(t, "artifacts")
	u.wantText("all", u.hub(), "All 15", "Page 1 of 2", "DOCUMENTS")
	seen := map[string]int{}
	for range 4 {
		kind := ""
		for _, r := range u.rows() {
			if kind != "" && kind != r.Kind {
				kind = "mixed"
				break
			}
			kind = r.Kind
		}
		seen[kind] = len(u.rows())
		u.press("f")
	}
	if want := map[string]int{"mixed": 10, "question": 2, "document": 10, "pr": 1}; fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Errorf("rows by type = %v, want %v", seen, want)
	}
	u.a.hubAction("task.hub_filter_artifacts", map[string]any{"type": "document"})
	u.press(">")
	if n := len(u.rows()); n != 2 {
		t.Errorf("the second page of documents has %d rows, want 2:\n%s", n, u.hub())
	}
	u.set("setting", "ui.tasks_hub_filter_bar", "value", false)
	if strings.Contains(u.hub(), "Questions 2") {
		t.Error("ui.tasks_hub_filter_bar off must hide the types")
	}
}

func TestShowingAnOlderThreadTurnsToItsPage(t *testing.T) {
	u := pagedHub(t, "thread")
	u.toRow("turn", "turn-23")
	showAt(t, u.a, pageTasks, "turn-02")
	if got := u.focused(); got != (domain.Ref{Kind: "turn", ID: "turn-02"}) {
		t.Errorf("focused %v, want turn-02", got)
	}
}
