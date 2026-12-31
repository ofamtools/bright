package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func newBulkTestDispatcher(t *testing.T) (*store.Store, *Dispatcher) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	return st, New(st, cat, nil, nil)
}

func TestMarkToggleAndClearUniversal(t *testing.T) {
	ctx := context.Background()
	st, disp := newBulkTestDispatcher(t)

	taskRec, err := st.Create(ctx, "task", "task-m1", map[string]any{"title": "Marked Task", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	docRec, err := st.Create(ctx, "document", "doc-m1", map[string]any{"title": "Marked Doc"})
	if err != nil {
		t.Fatal(err)
	}
	linkRec, err := st.Create(ctx, "link", "link-m1", map[string]any{"title": "Marked Link", "url": "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}

	// Toggle mark on across 3 different noun kinds.
	for _, rec := range []domain.Record{taskRec, docRec, linkRec} {
		res, err := disp.Execute(ctx, "record.toggle_mark", map[string]any{"kind": rec.Kind, "id": rec.ID})
		if err != nil {
			t.Fatalf("toggle_mark %s: %v", rec.Ref(), err)
		}
		got, ok := res.Data.(domain.Record)
		if !ok || !got.BoolProp("marked") {
			t.Fatalf("expected %s marked=true, got %#v", rec.Ref(), res.Data)
		}
	}

	// Toggle link back off.
	res, err := disp.Execute(ctx, "record.toggle_mark", map[string]any{"kind": linkRec.Kind, "id": linkRec.ID})
	if err != nil {
		t.Fatalf("toggle_mark off: %v", err)
	}
	if rec := res.Data.(domain.Record); rec.BoolProp("marked") {
		t.Fatal("expected link marked=false after second toggle")
	}

	// Clear marks filtered by kind=document leaves task marked.
	clearRes, err := disp.Execute(ctx, "record.clear_marks", map[string]any{"kind": "document"})
	if err != nil {
		t.Fatalf("clear_marks document: %v", err)
	}
	clearData := clearRes.Data.(map[string]any)
	if clearData["count"] != 1 {
		t.Fatalf("clear_marks(document) count = %v, want 1", clearData["count"])
	}
	if d, _ := st.Get(ctx, docRec.Ref()); d.BoolProp("marked") {
		t.Fatal("expected document to be unmarked")
	}
	if tk, _ := st.Get(ctx, taskRec.Ref()); !tk.BoolProp("marked") {
		t.Fatal("expected task to remain marked")
	}

	// Clear remaining marks universally.
	clearAll, err := disp.Execute(ctx, "record.clear_marks", map[string]any{})
	if err != nil {
		t.Fatalf("clear_marks all: %v", err)
	}
	if clearAll.Data.(map[string]any)["count"] != 1 {
		t.Fatalf("clear_marks all count = %v, want 1", clearAll.Data.(map[string]any)["count"])
	}
	if tk, _ := st.Get(ctx, taskRec.Ref()); tk.BoolProp("marked") {
		t.Fatal("expected task to be unmarked after clear_marks all")
	}
}

func TestBulkApplyOperationsAndExplicitRefs(t *testing.T) {
	ctx := context.Background()
	st, disp := newBulkTestDispatcher(t)

	targetTask, err := st.Create(ctx, "task", "task-target", map[string]any{"title": "Target Parent Task", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := st.Create(ctx, "task", "task-b1", map[string]any{"title": "Bulk Task 1", "status": "todo", "marked": true})
	if err != nil {
		t.Fatal(err)
	}
	d1, err := st.Create(ctx, "document", "doc-b1", map[string]any{"title": "Bulk Doc 1", "marked": true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. bulk.tag add without clearing marks (clearMarks=false)
	tagRes, err := disp.Execute(ctx, "bulk.tag", map[string]any{
		"tags":       "urgent, review",
		"mode":       "add",
		"clearMarks": false,
	})
	if err != nil {
		t.Fatalf("bulk.tag add: %v", err)
	}
	sum := tagRes.Data.(BulkSummary)
	if sum.Count != 2 || len(sum.Errors) != 0 {
		t.Fatalf("bulk.tag add summary = %+v", sum)
	}
	for _, ref := range []domain.Ref{t1.Ref(), d1.Ref()} {
		rec, _ := st.Get(ctx, ref)
		if !rec.HasTag("urgent") || !rec.HasTag("review") {
			t.Fatalf("%s missing tags: %v", ref, rec.Tags())
		}
		if !rec.BoolProp("marked") {
			t.Fatalf("%s should remain marked when clearMarks=false", ref)
		}
	}

	// 2. bulk.tag remove
	remRes, err := disp.Execute(ctx, "bulk.tag", map[string]any{
		"tags":       "review",
		"mode":       "remove",
		"clearMarks": false,
	})
	if err != nil {
		t.Fatalf("bulk.tag remove: %v", err)
	}
	if remRes.Data.(BulkSummary).Count != 2 {
		t.Fatalf("bulk.tag remove count = %d, want 2", remRes.Data.(BulkSummary).Count)
	}
	if rec, _ := st.Get(ctx, t1.Ref()); rec.HasTag("review") || !rec.HasTag("urgent") {
		t.Fatalf("unexpected tags after remove: %v", rec.Tags())
	}

	// 3. bulk.apply set_prop, star, pin, assign_task
	if _, err := disp.Execute(ctx, "bulk.apply", map[string]any{
		"operation":  "set_prop",
		"key":        "status",
		"value":      "in_progress",
		"clearMarks": false,
	}); err != nil {
		t.Fatalf("bulk.apply set_prop: %v", err)
	}
	if rec, _ := st.Get(ctx, t1.Ref()); rec.StringProp("status") != "in_progress" {
		t.Fatalf("t1 status = %q, want in_progress", rec.StringProp("status"))
	}

	if _, err := disp.Execute(ctx, "bulk.apply", map[string]any{
		"operation":  "star",
		"clearMarks": false,
	}); err != nil {
		t.Fatalf("bulk.apply star: %v", err)
	}
	if _, err := disp.Execute(ctx, "bulk.apply", map[string]any{
		"operation":  "pin",
		"clearMarks": false,
	}); err != nil {
		t.Fatalf("bulk.apply pin: %v", err)
	}
	for _, ref := range []domain.Ref{t1.Ref(), d1.Ref()} {
		rec, _ := st.Get(ctx, ref)
		if !rec.BoolProp("starred") || !rec.BoolProp("pinned") {
			t.Fatalf("%s expected starred & pinned", ref)
		}
	}

	if _, err := disp.Execute(ctx, "bulk.apply", map[string]any{
		"operation":  "assign_task",
		"taskId":     targetTask.ID,
		"clearMarks": false,
	}); err != nil {
		t.Fatalf("bulk.apply assign_task: %v", err)
	}
	rels, _ := st.Related(ctx, d1.Ref(), "")
	foundTaskRel := false
	for _, rel := range rels {
		if rel.To == targetTask.Ref() || rel.From == targetTask.Ref() {
			foundTaskRel = true
			break
		}
	}
	if !foundTaskRel {
		t.Fatalf("expected d1 to be linked to %s, rels=%+v", targetTask.Ref(), rels)
	}

	// 4. bulk.archive archives all marked records and clears marks by default!
	archRes, err := disp.Execute(ctx, "bulk.archive", map[string]any{})
	if err != nil {
		t.Fatalf("bulk.archive: %v", err)
	}
	archSum := archRes.Data.(BulkSummary)
	if archSum.Count != 2 || len(archSum.Errors) != 0 || !archSum.Cleared {
		t.Fatalf("bulk.archive summary = %+v", archSum)
	}
	for _, ref := range []domain.Ref{t1.Ref(), d1.Ref()} {
		rec, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatalf("archived record %s should remain recoverable: %v", ref, err)
		}
		if !rec.BoolProp("archived") {
			t.Fatalf("expected %s archived=true", ref)
		}
		if rec.BoolProp("marked") {
			t.Fatalf("expected %s marked=false after bulk.archive", ref)
		}
	}

	// 5. Explicit refs arg in CLI/MCP (including a missing ref captured cleanly in errors).
	t3, _ := st.Create(ctx, "task", "task-b3", map[string]any{"title": "Explicit Ref Task"})
	expRes, err := disp.Execute(ctx, "bulk.apply", map[string]any{
		"operation": "star",
		"refs":      []string{t3.Ref().String(), "task:does-not-exist"},
	})
	if err != nil {
		t.Fatalf("bulk.apply explicit refs: %v", err)
	}
	expSum := expRes.Data.(BulkSummary)
	if expSum.Count != 1 || len(expSum.Updated) != 1 || len(expSum.Errors) != 1 {
		t.Fatalf("explicit refs summary = %+v, want 1 updated + 1 error", expSum)
	}
	if rec, _ := st.Get(ctx, t3.Ref()); !rec.BoolProp("starred") {
		t.Fatal("expected explicit ref task to be starred")
	}
}

func TestBulkCompanionPaneSpawnActions(t *testing.T) {
	ctx := context.Background()
	st, disp := newBulkTestDispatcher(t)

	parentPane, err := st.Create(ctx, "pane", "pane-parent", map[string]any{
		"title":   "Agent Main",
		"harness": "claude",
		"cwd":     "/tmp",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Headless CLI/MCP executes directly and sets UIEffect.
	shellRes, err := disp.Execute(ctx, "pane.spawn_shell", map[string]any{
		"parentId": parentPane.ID,
	})
	if err != nil {
		t.Fatalf("pane.spawn_shell: %v", err)
	}
	if shellRes.UIEffect != "pane.spawn_shell" {
		t.Fatalf("shellRes.UIEffect = %q, want pane.spawn_shell", shellRes.UIEffect)
	}
	shellRec := shellRes.Data.(domain.Record)
	if shellRec.StringProp("parentId") != parentPane.ID || shellRec.StringProp("cwd") != "/tmp" || shellRec.StringProp("sideRole") != "shell" {
		t.Fatalf("unexpected shell pane props: %+v", shellRec.Props)
	}

	editorRes, err := disp.Execute(ctx, "pane.spawn_editor", map[string]any{
		"parentId": parentPane.ID,
		"path":     "/tmp/README.md",
		"editor":   "nvim",
	})
	if err != nil {
		t.Fatalf("pane.spawn_editor: %v", err)
	}
	if editorRes.UIEffect != "pane.spawn_editor" {
		t.Fatalf("editorRes.UIEffect = %q, want pane.spawn_editor", editorRes.UIEffect)
	}
	edRec := editorRes.Data.(domain.Record)
	if edRec.StringProp("parentId") != parentPane.ID || edRec.StringProp("sideRole") != "editor" {
		t.Fatalf("unexpected editor pane props: %+v", edRec.Props)
	}

	// When TUI UIHook is attached and invoked with empty args, returns UIEffect without spawning.
	disp.SetUIHandler(func(actionID string, args map[string]any) (Result, bool, error) {
		return Result{}, false, nil
	})
	tuiRes, err := disp.Execute(ctx, "pane.spawn_shell", map[string]any{})
	if err != nil {
		t.Fatalf("pane.spawn_shell in TUI: %v", err)
	}
	if tuiRes.UIEffect != "pane.spawn_shell" || tuiRes.Data != nil {
		t.Fatalf("expected TUI UIEffect without immediate spawn, got %+v", tuiRes)
	}
}

// All of it is one step: one undo brings every record back, with what is below the marked ones.
func TestBulkArchiveIsOneBatch(t *testing.T) {
	ctx := context.Background()
	st, disp := newBulkTestDispatcher(t)
	disp.SetOwner(func() bool { return true })
	for _, l := range []struct{ kind, id, parent string }{
		{"lane", "root", ""}, {"lane", "kid", "root"}, {"lane", "other", ""}, {"task", "top", ""}, {"task", "sub", "top"},
	} {
		props := map[string]any{"title": l.id, "marked": l.parent == ""}
		if l.parent != "" {
			props["parentId"] = l.parent
		}
		if _, err := st.Create(ctx, l.kind, l.id, props); err != nil {
			t.Fatal(err)
		}
	}
	res, err := disp.Execute(ctx, "bulk.archive", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum := res.Done.(BulkSummary); sum.Count != 3 || len(sum.Errors) != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	originallyMarked := map[domain.Ref]bool{
		{Kind: "lane", ID: "root"}:  true,
		{Kind: "lane", ID: "other"}: true,
		{Kind: "task", ID: "top"}:   true,
	}
	check := func(when string, archived bool) {
		t.Helper()
		for _, ref := range []domain.Ref{{Kind: "lane", ID: "root"}, {Kind: "lane", ID: "kid"}, {Kind: "lane", ID: "other"}, {Kind: "task", ID: "top"}, {Kind: "task", ID: "sub"}} {
			wantMarked := !archived && originallyMarked[ref]
			if rec, err := st.Get(ctx, ref); err != nil || rec.BoolProp("archived") != archived || rec.BoolProp("marked") != wantMarked {
				t.Errorf("%s: %s is %v (%v)", when, ref, rec.Props, err)
			}
		}
	}
	check("archived", true)
	if _, err := st.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	check("after one undo", false)
}

func TestBulkArchiveOfPanesIsNotShownBeforehand(t *testing.T) {
	ctx := context.Background()
	st, disp := newBulkTestDispatcher(t)
	for _, kind := range []string{"pane", "document"} {
		if _, err := st.Create(ctx, kind, "x", map[string]any{"title": "X", "marked": true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.NewWindow().Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := disp.Forecast("bulk.archive", nil, st.Latest()); ok {
		t.Error("closing a terminal is shown before it is done")
	}
	if f, ok := disp.Forecast("bulk.archive", map[string]any{"kind": "document"}, st.Latest()); !ok || len(f.Change().Parts()) != 1 {
		t.Error("a document alone has to wait")
	}
	if _, err := disp.Execute(ctx, "bulk.archive", nil); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"pane", "document"} {
		if rec, _ := st.Get(ctx, domain.Ref{Kind: kind, ID: "x"}); !rec.BoolProp("archived") || rec.BoolProp("marked") {
			t.Errorf("the %s is %v", kind, rec.Props)
		}
	}
}
