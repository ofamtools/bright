package app

import (
	"encoding/json"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// rootsTasks opens Tasks with ui.tasks_list = roots, in the layout that the page has by default.
func rootsTasks(t *testing.T) *hubUI {
	t.Helper()
	u := newHub(t, 150, 40)
	u.set("setting", "ui.tasks_layout", "value", "lanes")
	u.set("setting", "ui.tasks_list", "value", "roots")
	u.a.ui.inspectorOpen = false
	u.task("web", "Website", "todo")
	u.subtask("web1", "web", "Front page", "todo")
	u.add("task", "web11", map[string]any{"title": "Banner", "status": "todo", "level": 3, "order": 5, "parentId": "web1"})
	u.task("old", "Finished thing", "done")
	u.subtask("old1", "old", "Finished part", "done")
	u.task("half", "Closed too early", "done")
	u.subtask("half1", "half", "Forgotten part", "todo")
	u.task("garden", "Garden", "todo")
	u.task("trip", "Trip", "todo")
	u.screen()
	u.press("g", "g")
	return u
}

func (u *hubUI) wantTasks(want ...string) {
	u.t.Helper()
	got := u.screen()
	for _, title := range []string{"Website", "Front page", "Banner", "Finished thing", "Finished part", "Closed too early", "Forgotten part", "Garden", "Trip"} {
		listed := strings.Contains(got, "○ "+title) || strings.Contains(got, "✓ "+title)
		if wanted := strings.Contains("|"+strings.Join(want, "|")+"|", "|"+title+"|"); listed != wanted {
			u.t.Fatalf("%q listed: %v, want %v\n%s", title, listed, wanted, got)
		}
	}
}

func (u *hubUI) wantOn(id string) {
	u.t.Helper()
	u.screen()
	if got := u.a.tasksFacts().Focused.ID; got != id {
		u.t.Fatalf("the cursor is on %q, want %q\n%s", got, id, u.screen())
	}
}

func TestRootTasksOpenInTheSamePlace(t *testing.T) {
	u := rootsTasks(t)
	u.wantTasks("Website", "Closed too early", "Garden", "Trip")
	if row := u.line("Closed too early"); !strings.Contains(row, "1 open") {
		t.Fatalf("a finished task with open ones says so: %q", row)
	}
	u.press("j", "k", "space")
	u.wantOn("web1")
	got := u.screen()
	for _, title := range []string{"Website", "Front page", "Banner"} {
		if !strings.Contains(got, title) {
			t.Fatalf("%q is missing in the opened task\n%s", title, got)
		}
	}
	if strings.Contains(got, "Garden") {
		t.Fatalf("other root tasks do not show in an opened one\n%s", got)
	}
	hasBanner := func(want bool) {
		t.Helper()
		if strings.Contains(u.screen(), "Banner") != want {
			t.Fatalf("Banner listed: %v, want %v\n%s", !want, want, u.screen())
		}
		if u.a.tasksFacts().Extra["hubFocus"] == "true" {
			t.Fatal("the keys of the list went to the hub")
		}
	}
	u.press("space") // folds in place, as in the tree
	hasBanner(false)
	u.press("l")
	hasBanner(true)
	u.press("l") // unfolded already
	u.wantOn("web1")
	u.press("j", "l") // nothing below it
	u.wantOn("web11")
	u.press("k", "h")
	hasBanner(false)
	u.wantOn("web1")
	u.press("h")
	u.wantOn("web")
	u.wantTasks("Website", "Closed too early", "Garden", "Trip")
	u.press("G", "l", "left")
	u.wantOn("trip")
	u.press("g", "g", "right", "backspace") // at once, whatever is unfolded
	u.wantOn("web")
	u.press("ctrl+w", "l")
	u.screen()
	if u.a.tasksFacts().Extra["hubFocus"] != "true" {
		t.Fatal("ctrl+w l goes to the hub")
	}
	u.press("ctrl+w", "h")
	u.set("setting", "ui.tasks_list", "value", "tree")
	u.screen()
	u.press("l") // one tree: as ever
	if u.screen(); u.a.tasksFacts().Extra["hubFocus"] != "true" {
		t.Fatal("l goes to the hub in the tree")
	}
}

func TestDoneRootTaskLeavesAndComesBack(t *testing.T) {
	u := rootsTasks(t)
	u.press("j", "j")
	u.wantOn("garden")
	u.a.runAction("task.complete", map[string]any{"id": "garden"})
	u.wantOn("trip")
	u.wantTasks("Website", "Closed too early", "Trip")
	u.press("u", "y")
	u.wantTasks("Website", "Closed too early", "Garden", "Trip")
	u.wantOn("trip")
	u.press("k")
	u.wantOn("garden")
	u.press("t", "w", "t", "w", "t", "w") // the Done view
	u.wantTasks("Finished thing", "Closed too early")
}

func TestNewTasksGoIntoTheScreenThatShows(t *testing.T) {
	u := rootsTasks(t)
	parentOf := func(title string) string {
		t.Helper()
		return u.find("task", "title", title).StringProp("parentId")
	}
	u.press("o")
	u.text("Another root")
	u.press("esc")
	if got := parentOf("Another root"); got != "" {
		t.Fatalf("a task made among the root tasks is under %q", got)
	}
	u.press("k", "space", "o")
	u.text("Beside the front page")
	u.press("esc", "g", "g", "o") // from the heading
	u.text("First of all")
	u.press("esc")
	u.wantOn(u.find("task", "title", "First of all").ID)
	if a, b := parentOf("Beside the front page"), parentOf("First of all"); a != "web" || b != "web" {
		t.Fatalf("tasks made in an opened one go into it: %q %q", a, b)
	}
	u.press("backtab") // out of the opened task: the page follows it
	if got := parentOf("First of all"); got != "" || u.a.tasksFacts().Extra["taskList"] != "roots" {
		t.Fatalf("under %q, facts %v", got, u.a.tasksFacts().Extra)
	}
	u.wantOn(u.find("task", "title", "First of all").ID)
}

func TestSearchFromTheRootTasksFindsWhatIsInside(t *testing.T) {
	u := rootsTasks(t)
	u.press("/")
	u.text("banner")
	u.press("enter")
	u.wantTasks("Website")
	u.press("space")
	u.wantOn("web11")
	u.press("backspace", "esc", "/")
	u.text("finished thing")
	u.press("enter")
	u.wantTasks("Finished thing") // a search finds what is done too
	u.press("space")
	u.wantTasks("Finished thing", "Finished part")
}

// As a search all root tasks stay. The count and n lead to the ones with a match in them.
func TestSearchStyleAmongTheRootTasks(t *testing.T) {
	u := rootsTasks(t)
	u.press("/")
	u.text("forgotten")
	u.press("alt+/", "enter")
	u.wantTasks("Website", "Finished thing", "Closed too early", "Garden", "Trip")
	for title, found := range map[string]bool{"Garden": false, "Closed too early": true} {
		if row := strings.TrimSpace(u.line(title)); strings.HasSuffix(row, " 1") != found {
			t.Fatalf("the count of what is found is wrong: %q", row)
		}
	}
	u.press("g", "g", "n")
	u.wantOn("half")
	u.press("n") // round to the only one
	u.wantOn("half")
	u.press("space")
	u.wantOn("half1")
}

func TestTasksAreReachedOnTheirOwnScreen(t *testing.T) {
	u := rootsTasks(t)
	u.press("j", "j")
	u.wantOn("garden")
	u.press("T", "g", "g", "esc") // the modal has all tasks and its own rows
	u.wantOn("garden")
	u.a.tell(pageTasks, page.Reveal{Record: u.get("task", "half1")})
	u.wantOn("half1")
	u.press("h")
	u.wantOn("half")
	u.a.tell(pageTasks, page.Reveal{Record: u.get("task", "old")})
	u.wantOn("old")
	u.press("k")
	u.wantOn("trip") // and "old" is off the list again
	u.wantTasks("Website", "Closed too early", "Garden", "Trip")
	if _, err := u.a.dispatcher.Execute(t.Context(), "task.open_list", map[string]any{"id": "web11"}); err != nil {
		t.Fatal(err)
	}
	if _, handled, err := u.a.handleUIAction("task.open_list", map[string]any{"id": "web11"}); !handled || err != nil {
		t.Fatal(handled, err)
	}
	u.wantOn("web11")

	// A window that starts again stands where it was.
	p, _ := u.a.hosted.page(pageTasks)
	raw, err := json.Marshal(p.(page.Keeper).Keep(newPageSnapshot(u.a)))
	if err != nil {
		t.Fatal(err)
	}
	u.press("h")
	p.(page.Keeper).Resume(raw, newPageSnapshot(u.a))
	u.wantOn("web11")

	// The opened task is gone: its place among the root tasks is left.
	if err := u.st.Delete(t.Context(), domain.Ref{Kind: "task", ID: "web"}); err != nil {
		t.Fatal(err)
	}
	u.screen()
	if got := u.a.tasksFacts().Extra["openTask"]; got == "web" {
		t.Fatal("a deleted task stays open")
	}
}

func TestDockOpensTheScreenOfItsTask(t *testing.T) {
	u := rootsTasks(t)
	u.mux.add("p-deep", "Worker Deep", "web11", "running")
	u.screen()
	u.press("G") // on another root task
	u.wantOn("trip")
	u.press("ctrl+w", "j")
	if ref := u.focused(); ref.ID != "p-deep" {
		t.Fatalf("the dock is not reached: %s\n%s", ref, u.screen())
	}
	u.press("enter")
	u.screen()
	if f := u.a.tasksFacts(); f.Extra["task"] != "web11" || f.Extra["openTask"] != "web" {
		t.Fatalf("enter in the dock leads to %v\n%s", f.Extra, u.screen())
	}
}

func TestOpenedTaskAlwaysHasItsArrowBack(t *testing.T) {
	for _, layout := range []string{"lanes", "split"} {
		u := rootsTasks(t)
		u.set("setting", "ui.tasks_layout", "value", layout)
		u.screen()
		wantArrow := func(title string) {
			t.Helper()
			row := u.line("‹") // fails without one
			if arrow, name := strings.Index(row, "‹"), strings.Index(row, title); name < arrow {
				t.Fatalf("%s: the arrow stands before %q: %q", layout, title, row)
			}
		}
		u.press("G", "l") // nothing under it
		wantArrow("Trip")
		clickHitCenter(u.a, findHitZone(t, u.a, "page", "all_tasks", "trip", -1))
		u.wantOn("trip")
		u.press("/")
		u.text("banner")
		u.press("enter", "space") // a search does not fold
		wantArrow("Website")
	}
}

func TestDoneViewOfTodayListsFinishedRootTasks(t *testing.T) {
	u := rootsTasks(t)
	u.subtask("garden1", "garden", "Weeds", "done")
	for _, id := range []string{"old", "garden"} {
		u.set("task", id, "todayDate", todayISO())
	}
	u.screen()
	u.press("t", "w", "t", "w", "t", "w")
	u.wantTasks("Finished thing", "Closed too early")
	header := func(want string) {
		t.Helper()
		if row := u.line("Done ("); !strings.Contains(row, want) {
			t.Fatalf("%q is missing: %q", want, row)
		}
	}
	header("Done (2)")
	header("Today (1)")
	u.press("Y")
	u.line("☀ Finished thing")
	if got := u.screen(); strings.Contains(got, "Garden") {
		t.Fatalf("an open task is in the Done view\n%s", got)
	}
	header("Done (2)")
	header("Today (1)")
	if row := u.line("Assigned ("); !strings.Contains(row, "Assigned (1)") {
		t.Fatalf("the tab counts other tasks than the list: %q", row)
	}
}

func TestHelpNamesTheSectionUnderIt(t *testing.T) {
	u := rootsTasks(t)
	help := func(want string) {
		t.Helper()
		u.press("?")
		line := u.line("Page: tasks/")
		u.press("esc")
		if !strings.Contains(line, want) {
			t.Fatalf("the help says %q, want %q", line, want)
		}
	}
	help("Page: tasks/tasks:roots · Record: task · Website ·")
	u.press("ctrl+w", "l")
	help("Page: tasks/hub_split ·")
	if got := u.a.markContextSnapshot()["section"]; got != "hub_split" {
		t.Fatalf("a mark in the hub says %v", got)
	}
}
