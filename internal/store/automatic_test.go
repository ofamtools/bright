package store

import (
	"testing"

	"bright/internal/domain"
)

func TestUndoStepsOverAutomaticWrites(t *testing.T) {
	ctx := t.Context()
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
	if len(schema.Properties) != 2+len(gitNounProps()["worktree"])-1 {
		t.Errorf("%d properties", len(schema.Properties))
	}
	if set, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: GitTrackSetting}); set.BoolProp("value") {
		t.Error("the setting was switched back on")
	}
}
