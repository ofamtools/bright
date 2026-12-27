package app

import (
	"encoding/json"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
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
	u.press("u")
	u.wantTasks("Website", "Closed too early", "Garden", "Trip")
	u.wantOn("trip")
	u.press("k")
	u.wantOn("garden")
	u.press("alt+v", "alt+v", "alt+v") // the Done view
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
