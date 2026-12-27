package store

import (
	"context"
	"strings"
	"testing"

	"bright/internal/domain"
)

func seededStore(t *testing.T) (context.Context, *Store) {
	t.Helper()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	return ctx, st
}

func mustCreate(t *testing.T, st *Store, kind, id string, props map[string]any) domain.Record {
	t.Helper()
	rec, err := st.Create(context.Background(), kind, id, props)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestTagStripsItsTextAndFillsInValues(t *testing.T) {
	ctx, st := seededStore(t)
	mustCreate(t, st, "tag", "tag-hot", map[string]any{
		"name": "hot", "strip": true,
		"fillsIn": map[string]any{
			"*":    map[string]any{"status": "in_progress", "notOnTasks": "x"},
			"task": map[string]any{"priority": "p0"},
		},
	})
	made := mustCreate(t, st, "task", "", map[string]any{"title": "Fix #hot the #!ui login", "priority": "p2"})
	if made.Title() != "Fix the login" || !made.HasTag("hot") || !made.HasTag("ui") {
		t.Fatalf("title %q, tags %v", made.Title(), made.Tags())
	}
	if made.StringProp("priority") != "p0" || made.StringProp("status") != "in_progress" || made.StringProp("notOnTasks") != "" {
		t.Fatalf("filled in %v", made.Props)
	}
	chosen := mustCreate(t, st, "task", "", map[string]any{"title": "Slow #hot one", "priority": "p3"})
	if chosen.StringProp("priority") != "p3" {
		t.Fatalf("the tag replaced a chosen priority: %v", chosen.Props)
	}

	// A long text keeps its short title in step, also when the program that saves sends both.
	long := "Look into the very long story of the login page that nobody has read to its end #hot yet"
	task := mustCreate(t, st, "task", "", map[string]any{"title": "Later"})
	task, err := st.Patch(ctx, task.Ref(), map[string]any{"title": domain.CompactTaskTitle(long), "body": long})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(task.StringProp("body"), "#") || task.Title() != domain.CompactTaskTitle(task.StringProp("body")) || task.StringProp("priority") != "p0" {
		t.Fatalf("patched %v", task.Props)
	}

	// The tag acts when it comes. What the user changes later stays.
	if _, err := st.SetProperty(ctx, task.Ref(), "priority", "p3"); err != nil {
		t.Fatal(err)
	}
	if task, err = st.SetProperty(ctx, task.Ref(), "title", "Again #hot"); err != nil || task.StringProp("priority") != "p3" {
		t.Fatalf("the tag acted twice: %v %v", task.Props, err)
	}

	if _, err := st.Upsert(ctx, "setting", domain.TagProgramsSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	if off := mustCreate(t, st, "task", "", map[string]any{"title": "Plain #hot"}); off.Title() != "Plain #hot" || off.StringProp("priority") == "p0" || !off.HasTag("hot") {
		t.Fatalf("switched off: %v", off.Props)
	}
}

func TestAskTagMakesOneQuestion(t *testing.T) {
	ctx, st := seededStore(t)
	questions := func() []domain.Record {
		t.Helper()
		recs, err := st.List(ctx, domain.Query{Kind: "question", Tag: "ask"})
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	mustCreate(t, st, "task", "", map[string]any{"title": "Write about `#ask` in the guide"})
	if got := questions(); len(got) != 0 {
		t.Fatalf("a mention in code asked %v", got)
	}
	task := mustCreate(t, st, "task", "", map[string]any{"title": "Why is the build slow? #ask"})
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "Why is the build so slow? #ask"); err != nil {
		t.Fatal(err)
	}
	got := questions()
	if len(got) != 1 {
		t.Fatalf("%d questions, want 1", len(got))
	}
	q := got[0]
	if q.Title() != "Why is the build slow?" || q.StringProp("questionKind") != "my_question" || q.StringProp("direction") != "from_user" || q.StringProp("taskId") != task.ID {
		t.Fatalf("question %v", q.Props)
	}
	if rels, err := st.Related(ctx, task.Ref(), domain.MadeByTagEdge); err != nil || len(rels) != 1 {
		t.Fatalf("relations %v %v", rels, err)
	}
}
