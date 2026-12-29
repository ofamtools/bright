package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func openReviewPage(t *testing.T) (*hubUI, domain.Ref) {
	t.Helper()
	u := newHub(t, 140, 44)
	u.add("project", "shown", map[string]any{"title": "Shown project"})
	u.add("project", "other", map[string]any{"title": "Other project"})
	u.add("task", "t-1", map[string]any{"title": "Linked task", "projectId": "shown"})
	u.add("document", "d-1", map[string]any{"title": "Shown document", "body": "text", "projectId": "shown", "taskId": "t-1"})
	u.a.refreshCacheIfNeeded()
	ref := domain.Ref{Kind: "project", ID: "shown"}
	u.a.openRecordShow(ref)
	u.a.refreshCacheIfNeeded()
	if !u.a.ui.onPage(pageProject) || u.a.shownProject() != ref {
		t.Fatalf("a project opens on its review page:\n%s", u.screen())
	}
	return u, ref
}

// A window that is filtered to another project still shows what is in the open one.
func TestProjectReviewIgnoresTheProjectFilter(t *testing.T) {
	u, _ := openReviewPage(t)
	u.a.runAction("ui.filter_project", map[string]any{"project": "other"})
	u.a.refreshCacheIfNeeded()
	if scr := u.screen(); !strings.Contains(scr, "Shown document") || !strings.Contains(scr, "Overview (1)") {
		t.Fatalf("the document and the task are there:\n%s", scr)
	}
}

// Esc and enter belong to a focused dot first, esc then clears a search, and only then it leaves.
func TestProjectReviewLeavesKeysToDotsAndSearch(t *testing.T) {
	u, ref := openReviewPage(t)
	here := func(why string) {
		t.Helper()
		if !u.a.ui.onPage(pageProject) || u.a.shownProject() != ref {
			t.Fatalf("%s:\n%s", why, u.screen())
		}
	}
	u.screen()
	u.press(".")
	dot, ok := u.a.dots.Focused()
	if !ok {
		t.Fatalf("the document has a dot:\n%s", u.screen())
	}
	u.press("esc")
	if here("esc stays on the page"); u.a.dots.HasFocus() {
		t.Fatal("esc takes the focus from the dot")
	}

	u.a.activeSearchBuf().InsertText("shown")
	u.press("esc")
	if here("esc stays on the page"); u.a.searchBox().Text != "" {
		t.Fatal("esc clears the search")
	}

	u.press(".", "enter")
	u.a.refreshCacheIfNeeded()
	if got := u.a.showRef(); u.a.ui.onPage(pageShow) && got.ID == "d-1" || u.a.ui.onPage(pageProject) && u.a.shownProject() == ref {
		t.Fatalf("enter opens the dot %+v, not %v:\n%s", dot, got, u.screen())
	}

	u.a.openRecordShow(ref)
	u.press("esc")
	if u.a.ui.onPage(pageProject) {
		t.Fatalf("esc leaves when nothing else wants it:\n%s", u.screen())
	}
}

// Opening a project closes the quick checklist, as opening any other record does.
func TestProjectReviewClosesTheChecklistModal(t *testing.T) {
	u, ref := openReviewPage(t)
	u.a.switchPage(pageTasks)
	u.a.executeBoundAction("checklist.new_modal", nil)
	if !u.a.ui.checklistModalOpen() {
		t.Fatal("the checklist modal opens")
	}
	u.a.openRecordShow(ref)
	if u.a.ui.checklistModalOpen() || !u.a.ui.onPage(pageProject) {
		t.Fatalf("the project shows without the modal over it:\n%s", u.screen())
	}
}
