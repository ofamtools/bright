package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestStoreZeroMigrationAndRelations(t *testing.T) {
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Create a brand new custom noun on the fly with zero migrations!
	_, err = st.Create(ctx, "noun", "deployment", map[string]any{
		"plural": "Deployments",
		"icon":   "🚀",
		"color":  "emerald",
	})
	if err != nil {
		t.Fatalf("create custom noun: %v", err)
	}
	rec, err := st.Create(ctx, "deployment", "dep-01", map[string]any{
		"title":   "prod-us-east",
		"version": "1.0.0",
		"healthy": true,
	})
	if err != nil {
		t.Fatalf("create custom record: %v", err)
	}

	// Ad-hoc property added on the fly
	updated, err := st.SetProperty(ctx, rec.Ref(), "rollbackSha", "abc1234")
	if err != nil {
		t.Fatalf("set ad-hoc prop: %v", err)
	}
	if got := updated.StringProp("rollbackSha"); got != "abc1234" {
		t.Fatalf("want abc1234, got %q", got)
	}

	// Relate to a task
	task, err := st.Create(ctx, "task", "t-1", map[string]any{"title": "Ship release"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.Relate(ctx, task.Ref(), "deploys", updated.Ref(), nil); err != nil {
		t.Fatalf("relate: %v", err)
	}
	rels, err := st.Related(ctx, task.Ref(), "")
	if err != nil || len(rels) != 1 {
		t.Fatalf("expected 1 relation, got %d err=%v", len(rels), err)
	}

	// Undo restores prior state
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	reloaded, err := st.Get(ctx, task.Ref())
	if err == nil {
		t.Fatalf("expected task creation undone, still got %+v", reloaded)
	}
}

func TestTaskBodyAutoSyncAndBackfill(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 1. noun:task schema includes `body`.
	nounRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatalf("get noun:task: %v", err)
	}
	if _, ok := nounRec.NounSchema().PropertySpec("body"); !ok {
		t.Fatalf("noun:task schema missing body property")
	}

	// 2. Creating a task with a long title copies full text into `body` and ellipsizes `title`.
	longText := "Investigate every pane sidebar layout and make sure long task titles store full text in body while title stays compact ENDTOKEN"
	tk, err := st.Create(ctx, "task", "task-long", map[string]any{"title": longText})
	if err != nil {
		t.Fatalf("create long task: %v", err)
	}
	if tk.StringProp("body") != longText {
		t.Fatalf("expected body=%q, got %q", longText, tk.StringProp("body"))
	}
	if !strings.HasSuffix(tk.StringProp("title"), "…") || len([]rune(tk.StringProp("title"))) > domain.TaskTitleMaxLen+1 {
		t.Fatalf("expected compact ellipsized title, got %q", tk.StringProp("title"))
	}

	// 3. FormatTaskTreePrompt uses full body so dispatched agents never see truncated text.
	tree, err := st.TaskTree(ctx, tk.ID)
	if err != nil {
		t.Fatalf("TaskTree: %v", err)
	}
	if prompt := FormatTaskTreePrompt(tree); !strings.Contains(prompt, "ENDTOKEN") {
		t.Fatalf("FormatTaskTreePrompt truncated task body:\n%s", prompt)
	}

	// 4. Editing `body` auto-syncs derived `title`; setting a custom short `title` preserves `body`.
	newBody := "Completely rewritten long description for this task so derived title refreshes automatically NEWEND"
	updated, err := st.SetProperty(ctx, tk.Ref(), "body", newBody)
	if err != nil {
		t.Fatalf("patch body: %v", err)
	}
	if updated.StringProp("body") != newBody || !strings.HasPrefix(updated.StringProp("title"), "Completely rewritten") {
		t.Fatalf("expected title synced from body, got title=%q body=%q", updated.StringProp("title"), updated.StringProp("body"))
	}

	custom, err := st.SetProperty(ctx, tk.Ref(), "title", "Custom short title")
	if err != nil {
		t.Fatalf("patch custom short title: %v", err)
	}
	if custom.StringProp("title") != "Custom short title" || custom.StringProp("body") != newBody {
		t.Fatalf("custom short title must preserve body, got title=%q body=%q", custom.StringProp("title"), custom.StringProp("body"))
	}

	// 5. Short task leaves `body` empty.
	shortTk, err := st.Create(ctx, "task", "task-short", map[string]any{"title": "Short title"})
	if err != nil {
		t.Fatalf("create short task: %v", err)
	}
	if shortTk.StringProp("title") != "Short title" || shortTk.StringProp("body") != "" {
		t.Fatalf("short task should keep title only, got title=%q body=%q", shortTk.StringProp("title"), shortTk.StringProp("body"))
	}
}

func TestPaneRunStatusSinceChangesOnlyWithStatus(t *testing.T) {
	ctx := t.Context()
	st, _ := ledgerStore(t)
	noun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "pane"})
	if err != nil {
		t.Fatal(err)
	}
	if prop, ok := noun.NounSchema().PropertySpec(domain.RunStatusSinceProp); !ok || prop.Type != domain.PropDateTime {
		t.Fatalf("pane status timestamp schema = %+v", prop)
	}
	upsert := func(props map[string]any) domain.Record {
		t.Helper()
		rec, err := st.Upsert(ctx, "pane", "pane-clock", props)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	for _, status := range []string{"idle", "running", "needs_input", "running", "idle", "exited"} {
		rec := upsert(map[string]any{"runStatus": status})
		stamp := rec.UpdatedAt.UTC().Format(time.RFC3339Nano)
		if got := rec.StringProp(domain.RunStatusSinceProp); got != stamp {
			t.Fatalf("%s started at %q, want %q", status, got, stamp)
		}
		for _, patch := range []map[string]any{{"runStatus": status}, {"title": status}, {"runStatus": status, "lastOutput": status}} {
			if got := upsert(patch).StringProp(domain.RunStatusSinceProp); got != stamp {
				t.Fatalf("%v changed %s timestamp from %q to %q", patch, status, stamp, got)
			}
		}
	}
}
