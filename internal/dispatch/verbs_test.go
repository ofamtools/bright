package dispatch

import (
	"context"
	"errors"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestDynamicVerbRecordExecutionAndTypedSubstitution(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, nil, nil)
	disp := New(st, cat, nil, pipe)

	parentTask, err := st.Create(ctx, "task", "task-root", map[string]any{
		"title":  "Root Feature",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	focusedPR, err := st.Create(ctx, "pr", "pr-77", map[string]any{
		"title":  "Unified Step Runner PR",
		"branch": "feat/step-runner",
	})
	if err != nil {
		t.Fatalf("create pr: %v", err)
	}
	disp.SetFocusProvider(func() any { return focusedPR })

	// Create a live composed verb record via the ordinary universal record.create action!
	_, err = disp.Execute(ctx, "record.create", map[string]any{
		"kind": "verb",
		"id":   "task.quick_ship",
		"props": map[string]any{
			"title":       "Quick Ship Task",
			"actionId":    "task.quick_ship",
			"description": "Create a follow-up task, start it, and verify focus+task vars",
			"enabled":     true,
			"params": []map[string]any{
				{"name": "title", "type": "string", "required": true},
				{"name": "priority", "type": "string", "default": "p0"},
				{"name": "taskId", "type": "ref", "targetKind": "task"},
			},
			"steps": []map[string]any{
				{
					"id":     "create",
					"kind":   "record",
					"action": "task.create",
					"args":   map[string]any{"title": "$args.title", "priority": "$args.priority"},
				},
				{
					"id":     "start",
					"kind":   "record",
					"action": "record.set",
					"args":   map[string]any{"kind": "task", "id": "$last.id", "key": "status", "value": "in_progress"},
				},
				{
					"id":      "verify",
					"kind":    "shell",
					"command": "echo SHIP:$last.id:$focus.branch:$task.title",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("create verb record: %v", err)
	}

	// Dynamic discovery works immediately across ResolveActionSpec, FindActionByNounVerb, and AllActionSpecs.
	if sp, ok := disp.FindActionByNounVerb(ctx, "task", "quick_ship"); !ok || sp.ID != "task.quick_ship" {
		t.Fatalf("expected FindActionByNounVerb to find task.quick_ship, got %+v ok=%v", sp, ok)
	}

	// Execute the dynamic verb directly through Dispatcher.Execute!
	res, err := disp.Execute(ctx, "task.quick_ship", map[string]any{
		"title":  "Ship Dynamic Verbs",
		"taskId": parentTask.ID,
	})
	if err != nil {
		t.Fatalf("Execute dynamic verb: %v", err)
	}
	seqRes, ok := res.Data.(pipeline.SequenceResult)
	if !ok {
		t.Fatalf("expected pipeline.SequenceResult, got %T", res.Data)
	}
	if len(seqRes.Steps) != 3 || seqRes.Status != "passed" {
		t.Fatalf("unexpected sequence result: %+v", seqRes)
	}
	createdRec, ok := seqRes.Steps[0].Data.(domain.Record)
	if !ok || createdRec.Kind != "task" {
		t.Fatalf("expected step 0 to return created task record, got %T", seqRes.Steps[0].Data)
	}
	reloaded, err := st.Get(ctx, createdRec.Ref())
	if err != nil {
		t.Fatalf("reload created task: %v", err)
	}
	if reloaded.StringProp("status") != "in_progress" || reloaded.StringProp("priority") != "p0" {
		t.Fatalf("expected status=in_progress priority=p0, got status=%q priority=%q", reloaded.StringProp("status"), reloaded.StringProp("priority"))
	}
	wantOut := "SHIP:" + createdRec.ID + ":feat/step-runner:Root Feature"
	if seqRes.Output != wantOut {
		t.Fatalf("step 3 output = %q, want %q", seqRes.Output, wantOut)
	}
}

func TestDynamicVerbNestedCallAndCycleDetection(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)

	// Nested non-cyclic composition: custom.outer -> custom.inner -> task.create
	_, _ = st.Create(ctx, "verb", "custom.inner", map[string]any{
		"title":    "Inner",
		"actionId": "custom.inner",
		"steps": []map[string]any{
			{"kind": "record", "action": "task.create", "args": map[string]any{"title": "$args.title"}},
		},
	})
	_, _ = st.Create(ctx, "verb", "custom.outer", map[string]any{
		"title":    "Outer",
		"actionId": "custom.outer",
		"steps": []map[string]any{
			{"kind": "record", "action": "custom.inner", "args": map[string]any{"title": "Nested: $args.name"}},
			{"kind": "record", "action": "record.set", "args": map[string]any{"kind": "task", "id": "$last.last.id", "key": "status", "value": "review"}},
		},
	})

	res, err := disp.Execute(ctx, "custom.outer", map[string]any{"name": "Alpha"})
	if err != nil {
		t.Fatalf("nested verb failed: %v", err)
	}
	seq := res.Data.(pipeline.SequenceResult)
	updated, ok := seq.Last.(domain.Record)
	if !ok || updated.StringProp("status") != "review" || updated.Title() != "Nested: Alpha" {
		t.Fatalf("unexpected nested result: %+v", seq.Last)
	}

	// Indirect cycle: custom.a -> custom.b -> custom.a
	_, _ = st.Create(ctx, "verb", "custom.a", map[string]any{
		"title":    "Cycle A",
		"actionId": "custom.a",
		"steps":    []map[string]any{{"kind": "record", "action": "custom.b"}},
	})
	_, _ = st.Create(ctx, "verb", "custom.b", map[string]any{
		"title":    "Cycle B",
		"actionId": "custom.b",
		"steps":    []map[string]any{{"kind": "record", "action": "custom.a"}},
	})
	if _, err := disp.Execute(ctx, "custom.a", nil); !errors.Is(err, pipeline.ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected for custom.a -> custom.b -> custom.a, got %v", err)
	}
}

func TestDynamicVerbLifecycleDisableArchiveDeleteAndOptOut(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)

	rec, err := st.Create(ctx, "verb", "custom.ping", map[string]any{
		"title":    "Ping Verb",
		"actionId": "custom.ping",
		"enabled":  true,
		"steps":    []map[string]any{{"kind": "shell", "command": "echo PONG"}},
	})
	if err != nil {
		t.Fatalf("create verb: %v", err)
	}
	if len(disp.DynamicActionSpecs(ctx)) != 1 {
		t.Fatalf("expected 1 active dynamic verb, got %d", len(disp.DynamicActionSpecs(ctx)))
	}

	// Disable -> immediately hidden and rejected.
	_, _ = st.SetProperty(ctx, rec.Ref(), "enabled", false)
	if len(disp.DynamicActionSpecs(ctx)) != 0 {
		t.Fatalf("expected 0 dynamic verbs after disabling")
	}
	if _, err := disp.Execute(ctx, "custom.ping", nil); err == nil {
		t.Fatalf("expected disabled verb execution to fail")
	}

	// Re-enable -> immediately active again.
	_, _ = st.SetProperty(ctx, rec.Ref(), "enabled", true)
	if _, err := disp.Execute(ctx, "custom.ping", nil); err != nil {
		t.Fatalf("expected re-enabled verb to succeed, got %v", err)
	}

	// Archive -> immediately hidden.
	_, _ = st.SetProperty(ctx, rec.Ref(), "archived", true)
	if len(disp.DynamicActionSpecs(ctx)) != 0 {
		t.Fatalf("expected archived verb to be excluded")
	}

	// Unarchive -> active again.
	_, _ = st.SetProperty(ctx, rec.Ref(), "archived", false)
	if len(disp.DynamicActionSpecs(ctx)) != 1 {
		t.Fatalf("expected unarchived verb to return")
	}

	// Opt-out setting ui.dynamic_verbs=false hides all dynamic verbs.
	_, _ = st.Upsert(ctx, "setting", "ui.dynamic_verbs", map[string]any{"title": "Dynamic Verbs", "value": false})
	if len(disp.DynamicActionSpecs(ctx)) != 0 {
		t.Fatalf("expected ui.dynamic_verbs=false to hide dynamic verbs")
	}
	if _, err := disp.Execute(ctx, "custom.ping", nil); err == nil {
		t.Fatalf("expected ui.dynamic_verbs=false to block dynamic verb execution")
	}

	// Re-enable setting, then delete record -> gone.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.dynamic_verbs"}, "value", true)
	_ = st.Delete(ctx, rec.Ref())
	if len(disp.DynamicActionSpecs(ctx)) != 0 {
		t.Fatalf("expected deleted verb to be removed")
	}
}

func TestCatalogComposesAndVerbManagementHandlers(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	// Register a static Composes action to verify it routes through unified pipeline.RunSequence.
	_ = cat.Register(catalog.ActionSpec{
		ID:    "task.create_and_start",
		Title: "Create and Start",
		Composes: []catalog.CompositionStep{
			{Action: "task.create", Args: map[string]any{"title": "$args.title"}},
			{Action: "record.set", Args: map[string]any{"kind": "task", "id": "$last.id", "key": "status", "value": "in_progress"}},
		},
	})
	// Register verb management actions on this test catalog to test dispatchVerbAction.
	for _, id := range []string{"verb.list", "verb.create", "verb.run", "verb.validate"} {
		_ = cat.Register(catalog.ActionSpec{ID: id, Title: id})
	}
	disp := New(st, cat, nil, nil)

	res, err := disp.Execute(ctx, "task.create_and_start", map[string]any{"title": "Unified Static Composes"})
	if err != nil {
		t.Fatalf("static Composes execute: %v", err)
	}
	seq := res.Data.(pipeline.SequenceResult)
	if rec, ok := seq.Last.(domain.Record); !ok || rec.StringProp("status") != "in_progress" {
		t.Fatalf("expected status=in_progress from static Composes, got %+v", seq.Last)
	}

	// verb.create rejects direct self-cycles.
	if _, err := disp.Execute(ctx, "verb.create", map[string]any{
		"actionId": "custom.self",
		"steps":    []map[string]any{{"kind": "record", "action": "custom.self"}},
	}); err == nil {
		t.Fatal("expected verb.create to reject self-cycle")
	}

	// verb.create succeeds for valid verb, then verb.validate, verb.list, verb.run all succeed.
	if _, err := disp.Execute(ctx, "verb.create", map[string]any{
		"actionId": "custom.greet",
		"title":    "Greet",
		"steps":    []map[string]any{{"kind": "shell", "command": "echo hi-$args.who"}},
	}); err != nil {
		t.Fatalf("verb.create: %v", err)
	}
	valRes, err := disp.Execute(ctx, "verb.validate", map[string]any{"actionId": "custom.greet"})
	if err != nil || !valRes.Data.(map[string]any)["valid"].(bool) {
		t.Fatalf("verb.validate failed: %+v err=%v", valRes, err)
	}
	listRes, err := disp.Execute(ctx, "verb.list", nil)
	if err != nil || len(listRes.Data.([]domain.Record)) != 1 {
		t.Fatalf("verb.list failed: %+v err=%v", listRes, err)
	}
	runRes, err := disp.Execute(ctx, "verb.run", map[string]any{
		"actionId": "custom.greet",
		"args":     map[string]any{"who": "mabuchii"},
	})
	if err != nil || runRes.Data.(pipeline.SequenceResult).Output != "hi-mabuchii" {
		t.Fatalf("verb.run failed: %+v err=%v", runRes, err)
	}
}
