package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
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
	mustCreate(t, st, "task", "", map[string]any{"title": "Write about `a #ask` in the guide"})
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

func TestATagThatIsOnlyQuotedDoesNothing(t *testing.T) {
	ctx, st := seededStore(t)
	mustCreate(t, st, "tag", "tag-demo", map[string]any{"name": "demo", "fillsIn": map[string]any{"task": map[string]any{"priority": "p0"}}})
	acts := func(rec domain.Record) bool { return domain.HasTagName(rec.ActingTags(), "demo") }
	long := "Explain to everybody who reads the guide of the tags what the tag `a #demo` does to a task"
	for _, props := range []map[string]any{{"title": "Explain `a #demo`"}, {"title": long}, {"title": domain.CompactTaskTitle(long), "body": long}} {
		if rec := mustCreate(t, st, "task", "", props); !rec.HasTag("demo") || acts(rec) || rec.StringProp("priority") == "p0" {
			t.Fatalf("%v is only mentioned: %v", props, rec.Props)
		}
	}
	if rec := mustCreate(t, st, "task", "", map[string]any{"title": "Explain `a #demo`", "tags": []string{"demo"}}); !acts(rec) {
		t.Fatalf("somebody gave it the tag: %v", rec.Props)
	}
	rec := mustCreate(t, st, "task", "", map[string]any{"title": "Explain `a #demo`"})
	if again := mustCreate(t, st, "task", "", rec.Clone().Props); acts(again) {
		t.Fatalf("a copy mentions it too: %v", again.Props)
	}
	rec, err := st.Patch(ctx, rec.Ref(), map[string]any{"tags": rec.Tags(), "status": "todo"})
	if err != nil || acts(rec) {
		t.Fatalf("saving the same tags again: %v %v", rec.Props, err)
	}
	if rec, err = st.SetProperty(ctx, rec.Ref(), "title", "Do it #demo"); err != nil || !acts(rec) || rec.StringProp("priority") != "p0" {
		t.Fatalf("now it is meant: %v %v", rec.Props, err)
	}
	if rec, err = st.SetProperty(ctx, rec.Ref(), "title", "Do it `a #demo`"); err != nil || !acts(rec) {
		t.Fatalf("a tag that was given stays given: %v %v", rec.Props, err)
	}
}

// A program that saves a whole record sends the old list of mentions along with the new text.
func TestAFullSaveReadsTheMentionsAnew(t *testing.T) {
	ctx, st := seededStore(t)
	for _, name := range []string{"demo", "extra"} {
		mustCreate(t, st, "tag", "tag-"+name, map[string]any{"name": name, "fillsIn": map[string]any{"task": map[string]any{"priority": "p0"}}})
	}
	saves := map[string]func(was domain.Record, props map[string]any) domain.Record{
		"create": func(_ domain.Record, props map[string]any) domain.Record { return mustCreate(t, st, "task", "", props) },
		"patch": func(was domain.Record, props map[string]any) domain.Record {
			rec, err := st.Patch(ctx, was.Ref(), props)
			if err != nil {
				t.Fatal(err)
			}
			return rec
		},
	}
	for name, save := range saves {
		for _, tc := range []struct {
			title  string
			give   []string // tags that the caller adds
			acting string
		}{
			{title: "Explain `a #demo`"},
			{title: "Explain `a #demo` and `a #extra`"},
			{title: "Explain `a #demo` and `a #extra`", give: []string{"extra"}, acting: "extra"},
			{title: "Do it #demo", acting: "demo"},
			{title: "Do it #demo like `a #extra`", acting: "demo"},
		} {
			t.Run(name+" "+tc.title+strings.Join(tc.give, ""), func(t *testing.T) {
				was := mustCreate(t, st, "task", "", map[string]any{"title": "Explain `a #demo`"})
				props := was.Clone().Props
				props["title"], props["tags"] = tc.title, append(was.Tags(), tc.give...)
				rec := save(was, props)
				var acting []string
				for _, tag := range []string{"demo", "extra"} {
					if strings.Contains(tc.title, "#"+tag) && !rec.HasTag(tag) {
						t.Errorf("#%s cannot be found: %v", tag, rec.Tags())
					}
					if domain.HasTagName(rec.ActingTags(), tag) {
						acting = append(acting, tag)
					}
				}
				if got := strings.Join(acting, " "); got != tc.acting {
					t.Errorf("%q acts, want %q: %v", got, tc.acting, rec.Props)
				}
				if filled := rec.StringProp("priority") == "p0"; filled != (tc.acting != "") {
					t.Errorf("priority %q", rec.StringProp("priority"))
				}
				if v, has := rec.Props[domain.MentionedTags]; has && v == nil {
					t.Error("an empty list of mentions was saved")
				}
			})
		}
	}
	// A tag that was taken off and is given again is meant, whatever the old list says.
	rec := mustCreate(t, st, "task", "", map[string]any{"title": "Explain", "tags": []string{"demo"}, domain.MentionedTags: []string{"demo"}})
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{"tags": []string{}}); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Patch(ctx, rec.Ref(), map[string]any{"title": "Explain", "tags": []string{"demo"}, domain.MentionedTags: []string{"demo"}})
	if err != nil || !domain.HasTagName(rec.ActingTags(), "demo") {
		t.Fatalf("given again: %v %v", rec.Props, err)
	}
}

func TestATagFillsInWhatEveryRecordHas(t *testing.T) {
	ctx, st := seededStore(t)
	const day = "2026-01-31T09:00:00Z"
	mustCreate(t, st, "tag", "tag-old", map[string]any{"name": "old", "fillsIn": map[string]any{"*": map[string]any{"createdAt": day}}})
	mustCreate(t, st, "tag", "tag-q", map[string]any{"name": "q", "fillsIn": map[string]any{"task": map[string]any{"kind": "question", "id": "the-one", "updatedAt": day}}})
	mustCreate(t, st, "tag", "tag-wrong", map[string]any{"name": "wrong", "fillsIn": map[string]any{"task": map[string]any{"createdAt": "yesterday"}}})
	date := func(at time.Time) string { return at.Format(time.RFC3339) }
	if rec := mustCreate(t, st, "task", "", map[string]any{"title": "Was #old"}); date(rec.CreatedAt) != day || rec.Props["createdAt"] != nil {
		t.Fatalf("made on %s: %v", date(rec.CreatedAt), rec.Props)
	}
	made := mustCreate(t, st, "task", "", map[string]any{"title": "Why #q"})
	if got, err := st.Get(ctx, domain.Ref{Kind: "question", ID: "the-one"}); err != nil || got.Ref() != made.Ref() || date(got.UpdatedAt) != day {
		t.Fatalf("made %s: %v", made.Ref(), err)
	}
	task := mustCreate(t, st, "task", "", map[string]any{"title": "Later"})
	if got, err := st.SetProperty(ctx, task.Ref(), "title", "Later #old"); err != nil || date(got.CreatedAt) != day {
		t.Fatalf("changed: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "Later #wrong"); err == nil || !strings.Contains(err.Error(), "createdAt") {
		t.Fatalf("a wrong value has to say so: %v", err)
	}
	if _, err := st.Create(ctx, "task", "never", map[string]any{"title": "New #wrong"}); err == nil || !strings.Contains(err.Error(), "createdAt") {
		t.Fatalf("a wrong value has to say so: %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "never"}); err == nil {
		t.Fatal("nothing is made with a wrong value")
	}
}

func TestWithoutTagProgramsSkipsMakersAndFillsIn(t *testing.T) {
	ctx, st := seededStore(t)
	mustCreate(t, st, "tag", "tag-hot", map[string]any{
		"name": "hot", "strip": true,
		"fillsIn": map[string]any{
			"task": map[string]any{"priority": "p0"},
		},
	})

	// 1. Patching "tags": ["turn", "agent"] with WithoutTagPrograms attaches the tag without firing tag-agent's makes: agent_task.
	tr := mustCreate(t, st, "turn", "turn-no-prog", map[string]any{
		"title":  "Investigate agent latency",
		"prompt": "Why is the agent slow?",
		"status": "done",
	})
	updated, err := st.SetProperty(WithoutTagPrograms(ctx), tr.Ref(), "tags", []string{"turn", "agent", "ai"})
	if err != nil {
		t.Fatalf("SetProperty with WithoutTagPrograms: %v", err)
	}
	if !updated.HasTag("agent") || !updated.HasTag("ai") {
		t.Fatalf("expected classification tags attached, got %v", updated.Tags())
	}
	agentTasks, err := st.List(ctx, domain.Query{Kind: "agent_task"})
	if err != nil {
		t.Fatal(err)
	}
	if len(agentTasks) != 0 {
		t.Fatalf("WithoutTagPrograms must not fire makeByTags, got %d agent_task records: %+v", len(agentTasks), agentTasks)
	}

	// 2. Creating with WithoutTagPrograms skips strip and fillsIn.
	noProgTask, err := st.Create(WithoutTagPrograms(ctx), "task", "", map[string]any{
		"title":    "Keep #hot literal",
		"priority": "p2",
		"tags":     []string{"hot"},
	})
	if err != nil {
		t.Fatalf("Create with WithoutTagPrograms: %v", err)
	}
	if noProgTask.Title() != "Keep #hot literal" || noProgTask.StringProp("priority") != "p2" || !noProgTask.HasTag("hot") {
		t.Fatalf("WithoutTagPrograms should preserve text and skip fillsIn, got %+v", noProgTask.Props)
	}

	// 3. Release/pipeline bookkeeping kinds never fire tag programs for inline #agent or #ask mentions.
	for _, kind := range []string{"queue_entry", "release", "release_part", "run"} {
		mustCreate(t, st, kind, "", map[string]any{
			"title": "Ship fix for #agent and #ask tagging",
		})
	}
	if got, err := st.List(ctx, domain.Query{Kind: "agent_task"}); err != nil || len(got) != 0 {
		t.Fatalf("bookkeeping kinds must not spawn agent_tasks, got %d (err=%v)", len(got), err)
	}
	if got, err := st.List(ctx, domain.Query{Kind: "question", Tag: "ask"}); err != nil || len(got) != 0 {
		t.Fatalf("bookkeeping kinds must not spawn #ask questions, got %d (err=%v)", len(got), err)
	}

	// 4. Normal tag writes without WithoutTagPrograms still run tag programs as expected.
	tr2 := mustCreate(t, st, "turn", "turn-with-prog", map[string]any{
		"title":  "Fix flaky CI test",
		"prompt": "Fix flaky CI test",
		"status": "done",
	})
	if _, err := st.SetProperty(ctx, tr2.Ref(), "tags", []string{"turn", "agent"}); err != nil {
		t.Fatalf("normal SetProperty: %v", err)
	}
	if got, err := st.List(ctx, domain.Query{Kind: "agent_task"}); err != nil || len(got) != 1 {
		t.Fatalf("normal tag write should still fire makeByTags, got %d agent_tasks (err=%v)", len(got), err)
	}
}
