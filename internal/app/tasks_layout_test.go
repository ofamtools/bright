package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// useTasksLayout sets ui.tasks_layout. Tests that describe the split Tasks page pin it to
// "split"; the default is "lanes".
func useTasksLayout(t *testing.T, a *App, layout string) {
	t.Helper()
	ref := domain.Ref{Kind: "setting", ID: "ui.tasks_layout"}
	if _, err := a.store.SetProperty(context.Background(), ref, "value", layout); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
}

// The keys of the lanes layout, pressed in the real app: enter opens the drawer and focuses
// it, ctrl+w h goes back to the list, j moves the task it shows, and esc closes it.
func TestTasksLanesDrawerKeys(t *testing.T) {
	a := newTasksModalTestApp(t, 150, 40, "First task", "Second task")
	a.ui.page = pageTasks
	a.ui.inspectorOpen = false
	screen := func() string {
		renderApp(a)
		return screenText(a)
	}
	extra := func(key string) string { return a.tasksFacts().Extra[key] }

	if got := screen(); !strings.Contains(got, "TASK") || strings.Contains(got, "Overview") {
		t.Fatalf("the lanes list is the default and the drawer starts closed:\n%s", got)
	}
	pressKeys(a, "enter")
	if a.ui.majorMode == "insert" || extra("hubFocus") != "true" {
		t.Fatalf("enter opens the drawer, it does not edit: mode %q facts %v", a.ui.majorMode, a.tasksFacts().Extra)
	}
	if got := screen(); !strings.Contains(got, "Overview") {
		t.Fatalf("the drawer shows the hub:\n%s", got)
	}
	pressKeys(a, "ctrl+w", "h")
	if extra("hubFocus") == "true" || extra("drawer") != "open" {
		t.Fatalf("ctrl+w h leaves the drawer open: %v", a.tasksFacts().Extra)
	}
	before := a.tasksFacts().Focused.ID
	pressKeys(a, "j")
	if f := a.tasksFacts(); f.Focused.Kind != "task" || f.Focused.ID == before {
		t.Fatalf("j in the list moves the task the drawer shows: %v", f.Focused)
	}
	pressKeys(a, "l")
	if extra("hubFocus") != "true" {
		t.Fatal("l focuses the drawer")
	}
	pressKeys(a, "esc")
	if extra("hubFocus") == "true" || extra("drawer") == "open" {
		t.Fatalf("esc in the drawer closes it: %v", a.tasksFacts().Extra)
	}
	pressKeys(a, "ctrl+w", "l", "ctrl+w", "h", "esc")
	if extra("drawer") == "open" {
		t.Fatal("esc in the list closes an open drawer")
	}
	pressKeys(a, "i")
	if a.ui.majorMode != "insert" {
		t.Fatal("i still edits the title")
	}
}
