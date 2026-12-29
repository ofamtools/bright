package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// activeFixture is a Tasks page showing the Active view, with a clock the test moves.
type activeFixture struct {
	t *testing.T
	p page.Page
	s *fakeSnap
}

func newActiveFixture(t *testing.T, tasks ...domain.Record) *activeFixture {
	t.Helper()
	full, _ := Specs()
	f := &activeFixture{t: t, p: full.New(), s: newFakeSnap()}
	f.s.records["task"] = tasks
	f.p.Do(HubAction("task.hub_cycle_view", "active"), f.s)
	f.settle()
	return f
}

func (f *activeFixture) settle() { f.p.Do(page.Settle{W: f.s.w, H: f.s.h}, f.s) }

// after moves the clock; the page learns of it when it next settles, as before a draw.
func (f *activeFixture) after(d time.Duration) {
	f.s.now = f.s.now.Add(d)
	f.settle()
}

func (f *activeFixture) move(i int) {
	f.p.Do(page.Select{Index: i}, f.s)
	f.settle()
}

func (f *activeFixture) setStatus(id, status string, completedAt time.Time) {
	for i, r := range f.s.records["task"] {
		if r.ID != id {
			continue
		}
		props := map[string]any{"title": r.Props["title"], "status": status}
		if !completedAt.IsZero() {
			props["completedAt"] = completedAt.UTC().Format(time.RFC3339)
		}
		f.s.records["task"][i] = rec("task", id, props)
	}
	f.s.version++
	f.settle()
}

// want checks the rows of Active and the focused row; the tab count must equal the rows.
func (f *activeFixture) want(focused string, rows ...string) {
	f.t.Helper()
	p := f.p.(*Page)
	var got []string
	for _, r := range p.visible(f.s) {
		got = append(got, r.ID)
	}
	if strings.Join(got, ",") != strings.Join(rows, ",") {
		f.t.Fatalf("Active rows = %v, want %v", got, rows)
	}
	views := allTaskViews(allTasks(f.s), p.index.of(f.s), f.s, p.active.picker(f.s))
	if n := len(views[activeViewIndex].tasks); n != len(rows) {
		f.t.Fatalf("Active tab counts %d, rows shown %d", n, len(rows))
	}
	if fc := f.p.Facts(f.s); fc.Focused.ID != focused {
		f.t.Fatalf("focus on %q, want %q", fc.Focused.ID, focused)
	}
}

func task(id, status string) domain.Record {
	return rec("task", id, map[string]any{"title": id, "status": status})
}

func doneAt(id string, at time.Time) domain.Record {
	return rec("task", id, map[string]any{"title": id, "status": "done", "completedAt": at.UTC().Format(time.RFC3339)})
}

func TestActiveShowsInProgressAndRecentlyDone(t *testing.T) {
	now := newFakeSnap().now
	f := newActiveFixture(t,
		task("todo", "todo"), task("moving", "in_progress"), task("stuck", "blocked"), task("ready", "review"),
		doneAt("fresh", now.Add(-10*time.Minute)), doneAt("old", now.Add(-31*time.Minute)), task("undated", "done"),
		task("also", "in_progress"),
	)
	f.want("moving", "moving", "also", "fresh")

	// Nothing is pressed: the page asks to be woken when fresh leaves, and then it has left.
	wake := f.p.(page.Waker).WakeAt()
	if want := now.Add(20 * time.Minute); !wake.Equal(want) {
		t.Fatalf("WakeAt = %v, want %v", wake, want)
	}
	f.after(19 * time.Minute)
	f.want("moving", "moving", "also", "fresh")
	f.after(time.Minute)
	f.want("moving", "moving", "also")
	if wake := f.p.(page.Waker).WakeAt(); !wake.IsZero() {
		t.Fatalf("nothing left to expire, WakeAt = %v", wake)
	}
}

func TestActiveKeepsFocusedDoneTaskThenCountsFromWhenFocusLeft(t *testing.T) {
	f := newActiveFixture(t, task("a", "in_progress"), task("b", "in_progress"), task("c", "in_progress"))
	// Flat order keeps b above c when marked done so expiry also exercises cursor stability
	// when a row disappears from above the cursor.
	f.s.flags["ui.tasks_done_bottom"] = false
	f.move(1)
	f.setStatus("b", "done", f.s.now)
	f.after(45 * time.Minute) // well past 30 minutes, but it has the focus
	f.want("b", "a", "b", "c")

	f.move(2) // focus leaves: 30 more minutes from now
	f.after(29 * time.Minute)
	f.want("c", "a", "b", "c")
	f.after(time.Minute) // b leaves from above the cursor, which stays on c
	f.want("c", "a", "c")
}

func TestActiveDropsFocusedTaskThatLeftProgressWhenFocusLeaves(t *testing.T) {
	f := newActiveFixture(t, task("a", "in_progress"), task("b", "in_progress"), task("c", "in_progress"), task("d", "in_progress"))
	f.move(1)
	f.setStatus("b", "todo", time.Time{})
	f.want("b", "a", "b", "c", "d")
	f.move(3) // the owner moves to d; b goes, and the cursor is still on d
	f.want("d", "a", "c", "d")
}

func TestOldDoneTaskSeenInOtherViewsStaysOutOfActive(t *testing.T) {
	now := newFakeSnap().now
	f := newActiveFixture(t, task("a", "in_progress"), doneAt("old", now.Add(-2*time.Hour)), doneAt("fresh", now.Add(-20*time.Minute)))
	f.p.Do(HubAction("task.hub_cycle_view", "all"), f.s)
	f.move(1) // over the old done task
	f.move(2) // over the fresh one, 15 minutes later, then away
	f.after(15 * time.Minute)
	f.move(0)
	f.p.Do(HubAction("task.hub_cycle_view", "active"), f.s)
	f.settle()
	f.want("a", "a", "fresh") // fresh was looked at 0 minutes ago; old never joins
}

func TestActiveSettings(t *testing.T) {
	now := newFakeSnap().now
	tasks := []domain.Record{task("todo", "todo"), task("moving", "in_progress"), doneAt("fresh", now.Add(-time.Minute))}

	f := newActiveFixture(t, tasks...)
	f.s.records["setting"] = []domain.Record{rec("setting", "ui.tasks_active_done_minutes", map[string]any{"value": 0})}
	f.settle()
	f.want("moving", "moving")

	f = newActiveFixture(t, tasks...)
	f.s.flags["ui.tasks_active_in_progress_only"] = false
	f.settle()
	f.want("todo", "todo", "moving")
}

func TestActiveViewKeepsMultipleCreatedTasksVisibleAcrossEnter(t *testing.T) {
	f := newActiveFixture(t, task("moving", "in_progress"))
	t1 := task("new-1", "todo")
	f.s.records["task"] = append(f.s.records["task"], t1)
	f.s.version++
	f.p.Do(page.Created{Record: t1}, f.s)
	f.settle()
	f.want("new-1", "moving", "new-1")

	// Creating a second task (Enter / commit_and_new) must NOT make new-1 disappear!
	t2 := task("new-2", "todo")
	f.s.records["task"] = append(f.s.records["task"], t2)
	f.s.version++
	f.p.Do(page.Created{Record: t2}, f.s)
	f.settle()
	f.want("new-2", "moving", "new-1", "new-2")

	// Moving cursor away keeps both newly created tasks visible while still on Active view.
	f.move(0)
	f.want("moving", "moving", "new-1", "new-2")
}
