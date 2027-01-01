package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoStepsOverAutomaticWrites(t *testing.T) {
	ctx := ByUser(t.Context())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	task := domain.Ref{Kind: "task", ID: "task-1"}
	if _, err := st.Create(ctx, "task", task.ID, map[string]any{"title": "Before"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, task, "title", "After"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(Automatic(ctx), "worktree", "wt-1", map[string]any{"title": "shop (pay)"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Get(ctx, task)
	if err != nil || rec.Title() != "Before" {
		t.Errorf("undo left the title %q (%v)", rec.Title(), err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: "wt-1"}); err != nil {
		t.Errorf("undo removed the automatic record: %v", err)
	}
}

// A database from before git tracking gets the new properties and keeps the user's own.
func TestOlderDatabaseGetsGitProperties(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	noun := domain.Ref{Kind: "noun", ID: "worktree"}
	if _, err := st.Create(ctx, "noun", "worktree", map[string]any{
		"title": "Mine", "columns": []any{"title", "path"},
		"properties": []any{map[string]any{"name": "title", "type": "string"}, map[string]any{"name": "merged", "type": "string"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "setting", GitTrackSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := st.Get(ctx, noun)
	if err != nil {
		t.Fatal(err)
	}
	schema := rec.NounSchema()
	if _, ok := schema.PropertySpec("workDone"); !ok {
		t.Error("workDone is missing")
	}
	if spec, _ := schema.PropertySpec("merged"); spec.Type != "string" || rec.StringProp("title") != "Mine" || len(schema.Columns) != 2 {
		t.Errorf("the user's noun changed: %v", rec.Props)
	}
	if len(schema.Properties) != 2+len(lateNounProps()["worktree"])-1 {
		t.Errorf("%d properties", len(schema.Properties))
	}
	if set, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: GitTrackSetting}); set.BoolProp("value") {
		t.Error("the setting was switched back on")
	}
}

func TestDispatchedParentTaskIsTheHighestOne(t *testing.T) {
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, task := range []struct{ id, parent, at string }{
		{"top", "", ""}, {"root", "top", "2026-12-28T10:00:00Z"}, {"mid", "root", "2026-12-28T11:00:00Z"}, {"leaf", "mid", ""},
		{"x", "y", ""}, {"y", "x", ""}, // a circle
	} {
		if _, err := st.Create(ctx, "task", task.id, map[string]any{"title": task.id, "parentId": task.parent, "dispatchedAt": task.at}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"leaf": "root", "mid": "root", "root": "", "x": "", "gone": ""} {
		if got, ok := st.DispatchedParentTask(ctx, id); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", id, got, ok, want)
		}
	}
}
