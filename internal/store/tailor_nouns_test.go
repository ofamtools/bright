package store

import (
	"context"
	"path/filepath"
	"testing"

	"bright/internal/domain"
)

func openTailorTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	return st
}

// Creating a new noun automatically adds its child task and child lane under Tailor every noun
// whenever a Tailor root exists, and stays idempotent on repeat syncs.
func TestNewNounAutomaticallyGetsTailorTaskAndLane(t *testing.T) {
	ctx := context.Background()
	st := openTailorTestStore(t)

	rootTask, rootLane, err := st.EnsureTailorRoot(ctx, "proj-bright")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.Create(ctx, "noun", "widget", map[string]any{
		"plural": "Widgets",
		"icon":   "◈",
		"color":  "amber",
	}); err != nil {
		t.Fatal(err)
	}

	tasks, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	var nounTask domain.Record
	foundTask := 0
	for _, rec := range tasks {
		if rec.StringProp("parentId") == rootTask.ID && rec.StringProp(domain.TailorNounKindProp) == "widget" {
			nounTask = rec
			foundTask++
		}
	}
	if foundTask != 1 {
		t.Fatalf("expected 1 tailor task for widget, got %d", foundTask)
	}
	if nounTask.Title() != "Tailor Widgets" || nounTask.StringProp("projectId") != "proj-bright" {
		t.Fatalf("unexpected tailor task: title=%q projectId=%q", nounTask.Title(), nounTask.StringProp("projectId"))
	}

	lanes, err := st.List(ctx, domain.Query{Kind: "lane"})
	if err != nil {
		t.Fatal(err)
	}
	foundLane := 0
	for _, rec := range lanes {
		if rec.StringProp("parentId") == rootLane.ID && rec.StringProp(domain.TailorNounKindProp) == "widget" {
			if rec.StringProp("taskId") != nounTask.ID {
				t.Errorf("lane taskId = %q, want %q", rec.StringProp("taskId"), nounTask.ID)
			}
			if rec.Title() != "Tailor Widgets" {
				t.Errorf("lane title = %q, want Tailor Widgets", rec.Title())
			}
			foundLane++
		}
	}
	if foundLane != 1 {
		t.Fatalf("expected 1 tailor lane for widget, got %d", foundLane)
	}

	// Re-syncing must not create duplicate tasks or lanes.
	if _, err := st.SyncAllNounTailors(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	tasksAfter, _ := st.List(ctx, domain.Query{Kind: "task"})
	dupCount := 0
	for _, rec := range tasksAfter {
		if rec.StringProp("parentId") == rootTask.ID && rec.StringProp(domain.TailorNounKindProp) == "widget" {
			dupCount++
		}
	}
	if dupCount != 1 {
		t.Fatalf("expected idempotent tailor task count 1 after sync, got %d", dupCount)
	}
}

// Adding a missing action creates a child task under that noun's tailor task, including when
// that noun's tailor task is already marked done.
func TestAddMissingActionWorksWhenNounTailorTaskIsDone(t *testing.T) {
	ctx := context.Background()
	st := openTailorTestStore(t)

	rootTask, rootLane, err := st.EnsureTailorRoot(ctx, "proj-bright")
	if err != nil {
		t.Fatal(err)
	}
	repoNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	nounTask, _, err := st.ensureNounTailorUnder(ctx, repoNoun, rootTask, true, rootLane, true)
	if err != nil {
		t.Fatal(err)
	}
	// Mark the noun's tailor task done first.
	if _, err := st.SetProperty(ctx, nounTask.Ref(), "status", "done"); err != nil {
		t.Fatal(err)
	}

	wish, err := st.AddMissingAction(ctx, "repo", "Rebase current branch onto main", "Should work right from the Repos page")
	if err != nil {
		t.Fatalf("AddMissingAction: %v", err)
	}
	if wish.StringProp("parentId") != nounTask.ID {
		t.Fatalf("wish parentId = %q, want %q", wish.StringProp("parentId"), nounTask.ID)
	}
	if wish.StringProp(domain.TailorNounKindProp) != "repo" || !wish.HasTag(domain.MissingActionTag) {
		t.Fatalf("wish missing nounKind/tag: nounKind=%q tags=%v", wish.StringProp(domain.TailorNounKindProp), wish.Tags())
	}
	if wish.StringProp("status") != "todo" {
		t.Fatalf("wish status = %q, want todo", wish.StringProp("status"))
	}
	if !domain.IsMissingActionTask(wish, "repo", nounTask.ID) {
		t.Fatalf("IsMissingActionTask returned false for created wish")
	}
	// Parent tailor task stays done (not reopened or overwritten).
	afterParent, err := st.Get(ctx, nounTask.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if afterParent.StringProp("status") != "done" {
		t.Fatalf("parent tailor task status changed to %q, want done", afterParent.StringProp("status"))
	}
}
