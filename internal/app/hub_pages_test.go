package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/tasks"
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
	u.set("setting", "ui.tasks_thread_cards", "value", false)
	u.press("l")
	u.a.hubAction("task.hub_cycle_tab", map[string]any{"tab": tab})
	return u
}

func TestTasksThreadsDefaultShowsOneCardPerPane(t *testing.T) {
	u := newHub(t, 160, 50)
	u.task("full", "Full", "todo")
	u.mux.add("pane-a", "Alpha", "full", "idle")
	u.mux.add("pane-b", "Beta", "full", "idle")
	for i := 1; i <= 6; i++ {
		pane := "pane-a"
		if i%2 == 0 {
			pane = "pane-b"
		}
		u.add("turn", fmt.Sprintf("turn-%02d", i), map[string]any{
			"prompt": fmt.Sprintf("ASK-%02d", i), "response": "ok", "taskId": "full", "paneId": pane, "unread": true,
		})
	}
	u.selectTask("full")
	u.press("l")
	u.a.hubAction("task.hub_cycle_tab", map[string]any{"tab": "thread"})
	rows := u.rows()
	if len(rows) != 2 {
		t.Fatalf("default Tasks > Threads must show 1 card per pane (2 panes), got %d rows: %v", len(rows), rows)
	}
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
	u.press("/", "b", "e", "t", "a")
	pickFocused(u.a)
	u.wantRows("turn", 4, 8, 12, 16, 20)
	u.wantText("filter", u.hub(), "[Beta ▾]")

	u.press("f", "/", "a", "l", "p", "h", "a", "tab")
	pickFocused(u.a)
	u.wantText("both panes", u.hub(), "Alpha, Beta", "1–10 of 23")

	u.press("f", "tab") // the first choice is All Panes
	pickFocused(u.a)
	u.wantText("no filter", u.hub(), "[All Panes ▾]")
}

func TestArtifactsSplitByType(t *testing.T) {
	u := pagedHub(t, "artifacts")
	for i := 1; i <= 12; i++ {
		u.add("link", fmt.Sprintf("link-%02d", i), map[string]any{"title": fmt.Sprintf("Link %02d", i), "url": "https://example.com", "taskId": "full"})
	}
	u.a.refreshCacheIfNeeded()

	// Default ui.artifacts_by_kind=true: separate sections per present kind, independent
	// pagers per kind (Documents 12 -> Page 1 of 2, Links 12 -> Page 1 of 2), empty kinds hidden.
	hub := u.hub()
	u.wantText("per-kind sections", hub, "DECISIONS (2)", "DOCUMENTS & ARTIFACTS (12)", "LINKS (12)", "PULL REQUESTS (1)", "Page 1 of 2")
	u.wantNoText("empty kinds hidden", hub, "SNIPPETS", "VIDEOS", "ARTIFACTS & QUESTIONS")

	// Move cursor into Documents and page ONLY Documents to Page 2; Links stays on Page 1.
	u.toRow("document", "doc-12")
	u.press(">")
	docCount, linkCount := 0, 0
	for _, r := range u.rows() {
		switch r.Kind {
		case "document":
			docCount++
		case "link":
			linkCount++
		}
	}
	if docCount != 2 || linkCount != 10 {
		t.Fatalf("after paging Documents to page 2: docs=%d (want 2), links=%d (want 10)\n%s", docCount, linkCount, u.hub())
	}

	// Move cursor into Links and page ONLY Links to Page 2; Documents stays on Page 2.
	u.toRow("link", "link-12")
	u.press(">")
	docCount, linkCount = 0, 0
	for _, r := range u.rows() {
		switch r.Kind {
		case "document":
			docCount++
		case "link":
			linkCount++
		}
	}
	if docCount != 2 || linkCount != 2 {
		t.Fatalf("after paging Links to page 2: docs=%d (want 2), links=%d (want 2)\n%s", docCount, linkCount, u.hub())
	}

	// Filter bar `f` still narrows cleanly to a single type (resetting to page 1) and `>` turns to page 2.
	u.a.hubAction("task.hub_filter_artifacts", map[string]any{"type": "document"})
	if n := len(u.rows()); n != 10 {
		t.Errorf("documents page 1 after filtering has %d rows, want 10:\n%s", n, u.hub())
	}
	u.press(">")
	if n := len(u.rows()); n != 2 {
		t.Errorf("documents page 2 after filtering has %d rows, want 2:\n%s", n, u.hub())
	}
	u.set("setting", "ui.tasks_hub_filter_bar", "value", false)
	if strings.Contains(u.hub(), "Decisions 2") {
		t.Error("ui.tasks_hub_filter_bar off must hide the filter bar")
	}

	// Opt-out setting ui.artifacts_by_kind=false restores one combined pager.
	u.set("setting", "ui.tasks_hub_filter_bar", "value", true)
	u.set("setting", "ui.artifacts_by_kind", "value", false)
	u.a.hubAction("task.hub_filter_artifacts", map[string]any{"type": "all"})
	if n := len(u.rows()); n != 10 {
		t.Errorf("combined fallback mode should show 10 mixed rows on page 1, got %d", n)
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

// f on a thread card is the card's own key. Off the cards it still chooses the panes.
func TestFFlipsAThreadCardAndFiltersElsewhere(t *testing.T) {
	u := pagedHub(t, "thread")
	u.set("setting", "ui.tasks_thread_cards", "value", true)
	u.a.refreshCacheIfNeeded()
	u.a.tell(pageTasks, tasks.FocusHub(4))
	if got := u.focused().Kind; got != "turn" {
		t.Fatalf("the focus is on a %s, want a thread card", got)
	}
	u.press("f")
	if u.a.ui.hasOverlay() || !strings.Contains(u.a.ui.statusMsg, "Card view -> Turns") {
		t.Fatalf("f on a card: overlay %v, status %q", u.a.ui.hasOverlay(), u.a.ui.statusMsg)
	}
	u.press("f")
	if !strings.Contains(u.a.ui.statusMsg, "Card view -> Summary") {
		t.Fatalf("f again: status %q", u.a.ui.statusMsg)
	}
	u.press("k", "f") // k at the top goes to the filter
	u.wantText("dropdown", strings.Join(frameRows(u.a), "\n"), "[✓] All Panes")
}
