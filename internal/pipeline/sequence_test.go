package pipeline

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestExpandTypedVariables(t *testing.T) {
	taskRec := domain.Record{
		ID:   "task-42",
		Kind: "task",
		Props: map[string]any{
			"title":  "Unify step runner",
			"status": "in_progress",
			"points": 5,
			"meta": map[string]any{
				"owner": "alice",
			},
		},
	}
	focusRec := domain.Record{
		ID:   "pr-9",
		Kind: "pr",
		Props: map[string]any{
			"title":  "Fix step expansion",
			"branch": "feat/unified-steps",
		},
	}
	lastRec := domain.Record{
		ID:   "task-99",
		Kind: "task",
		Props: map[string]any{
			"title":  "Created child",
			"status": "todo",
		},
	}

	scope := Scope{
		Args: map[string]any{
			"count":   7,
			"enabled": true,
			"tags":    []string{"alpha", "beta"},
			"nested": map[string]any{
				"deep": map[string]any{"label": "ok"},
			},
		},
		Task: &TaskManifest{
			ID:     taskRec.ID,
			Title:  "Unify step runner",
			Status: "in_progress",
			Props:  taskRec.Props,
			Subtasks: []TaskSubtaskEntry{
				{ID: "sub-1", Title: "Write expand"},
			},
		},
		Last:       lastRec,
		LastOutput: "created task-99",
		Record:     taskRec,
		Focus:      focusRec,
		Legacy: map[string]string{
			"taskId": "task-42",
		},
	}

	expanded := ExpandArgs(map[string]any{
		"count":       "$args.count",
		"enabled":     "$args.enabled",
		"tags":        "$args.tags",
		"deep":        "$args.nested.deep.label",
		"taskId":      "$task.id",
		"subtaskId":   "$task.subtasks.0.id",
		"taskOwner":   "$task.meta.owner",
		"lastId":      "$last.id",
		"lastOutput":  "$last.output",
		"lastDataId":  "$last.data.id",
		"recordKind":  "$record.kind",
		"recordRef":   "$record.ref",
		"focusBranch": "$focus.branch",
		"focusId":     "${focus.id}",
		"missing":     "$args.does_not_exist",
		"mixed":       "Task $task.id ($task.status) -> $last.id on ${focus.branch}.",
		"legacyCombo": "{{taskId}} / $task.title",
		"escaped":     "$$args.count",
		"shellEnv":    "echo $HOME $MABUCHII_RUN_ID $task.id",
	}, scope)

	if got, ok := expanded["count"].(int); !ok || got != 7 {
		t.Fatalf("expected typed int 7 for $args.count, got %T (%v)", expanded["count"], expanded["count"])
	}
	if got, ok := expanded["enabled"].(bool); !ok || !got {
		t.Fatalf("expected typed bool true for $args.enabled, got %T (%v)", expanded["enabled"], expanded["enabled"])
	}
	tags, ok := expanded["tags"].([]string)
	if !ok || len(tags) != 2 || tags[0] != "alpha" || tags[1] != "beta" {
		t.Fatalf("expected typed []string for $args.tags, got %T (%v)", expanded["tags"], expanded["tags"])
	}
	// Mutating expanded slice must not mutate original scope.
	tags[0] = "mutated"
	if scope.Args["tags"].([]string)[0] != "alpha" {
		t.Fatalf("expected cloned slice so scope.Args is immutable")
	}

	checks := map[string]string{
		"deep":        "ok",
		"taskId":      "task-42",
		"subtaskId":   "sub-1",
		"taskOwner":   "alice",
		"lastId":      "task-99",
		"lastOutput":  "created task-99",
		"lastDataId":  "task-99",
		"recordKind":  "task",
		"recordRef":   "task:task-42",
		"focusBranch": "feat/unified-steps",
		"focusId":     "pr-9",
		"mixed":       "Task task-42 (in_progress) -> task-99 on feat/unified-steps.",
		"legacyCombo": "task-42 / Unify step runner",
		"escaped":     "$args.count",
		"shellEnv":    "echo $HOME $MABUCHII_RUN_ID task-42",
	}
	for k, want := range checks {
		if got, _ := expanded[k].(string); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if _, exists := expanded["missing"]; exists {
		t.Errorf("expected unresolved whole-value $args.does_not_exist to be omitted, got %v", expanded["missing"])
	}

	// Shell JSON output supports nested dot-path lookup on $last.
	jsonScope := Scope{Last: `{"sha":"deadbeef","count":3}`, LastOutput: `{"sha":"deadbeef","count":3}`}
	if got := ExpandString("sha=$last.sha", jsonScope); got != "sha=deadbeef" {
		t.Fatalf("expected JSON string descent on $last.sha, got %q", got)
	}
}

func TestRunSequenceUnifiedSteps(t *testing.T) {
	ctx := context.Background()
	var capturedCount any
	var capturedID string

	invoker := func(_ context.Context, actionID string, args map[string]any) (any, error) {
		switch actionID {
		case "task.create":
			return domain.Record{
				ID:   "task-created-1",
				Kind: "task",
				Props: map[string]any{
					"title":  args["title"],
					"status": "todo",
				},
			}, nil
		case "task.tag":
			capturedID, _ = args["id"].(string)
			capturedCount = args["count"]
			return map[string]any{"tagged": capturedID, "count": capturedCount}, nil
		default:
			return nil, errors.New("unexpected action: " + actionID)
		}
	}

	steps := []StepSpec{
		{
			ID:     "s1",
			Kind:   "record",
			Action: "task.create",
			Args:   map[string]any{"title": "$args.title"},
		},
		{
			ID:      "s2",
			Kind:    "shell",
			Command: "echo CREATED:$last.id:$task.id",
		},
		{
			ID:     "s3",
			Kind:   "gate",
			Expect: "CREATED:task-created-1:task-parent",
		},
		{
			ID:     "s4",
			Kind:   "record",
			Action: "task.tag",
			Args: map[string]any{
				"id":    "$args.targetId",
				"count": "$args.count",
			},
		},
	}

	res, err := RunSequence(ctx, steps, SequenceOptions{
		MayStart: func(context.Context, domain.ProgramStart) error { return nil },
		CallerID: "verb.demo_flow",
		Scope: Scope{
			Args: map[string]any{
				"title":    "Child task",
				"targetId": "task-created-1",
				"count":    3,
			},
			Task: domain.Record{ID: "task-parent", Kind: "task", Props: map[string]any{"title": "Parent"}},
		},
		Invoker: invoker,
	})
	if err != nil {
		t.Fatalf("RunSequence: %v", err)
	}
	if res.Status != "passed" || len(res.Steps) != 4 {
		t.Fatalf("unexpected sequence result: %+v", res)
	}
	if capturedID != "task-created-1" {
		t.Fatalf("expected capturedID task-created-1, got %q", capturedID)
	}
	if n, ok := capturedCount.(int); !ok || n != 3 {
		t.Fatalf("expected typed int 3 for count, got %T (%v)", capturedCount, capturedCount)
	}
}

func TestRunSequenceCycleAndDepthDetection(t *testing.T) {
	ctx := context.Background()

	// 1. Direct self-recursion: v.self -> v.self
	var runSelf func(context.Context) error
	runSelf = func(c context.Context) error {
		_, err := RunSequence(c, []StepSpec{{Kind: "record", Action: "v.self"}}, SequenceOptions{
			CallerID: "v.self",
			Invoker: func(sc context.Context, _ string, _ map[string]any) (any, error) {
				return nil, runSelf(sc)
			},
		})
		return err
	}
	if err := runSelf(ctx); !errors.Is(err, ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected on self recursion, got %v", err)
	} else if !strings.Contains(err.Error(), "v.self -> v.self") {
		t.Fatalf("expected cycle trace in error, got %q", err.Error())
	}

	// 2. Indirect cycle: v.a -> v.b -> v.a
	var runNamed func(context.Context, string) error
	runNamed = func(c context.Context, name string) error {
		next := "v.b"
		if name == "v.b" {
			next = "v.a"
		}
		_, err := RunSequence(c, []StepSpec{{Kind: "record", Action: next}}, SequenceOptions{
			CallerID: name,
			Invoker: func(sc context.Context, actionID string, _ map[string]any) (any, error) {
				return nil, runNamed(sc, actionID)
			},
		})
		return err
	}
	if err := runNamed(ctx, "v.a"); !errors.Is(err, ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected on indirect cycle, got %v", err)
	} else if !strings.Contains(err.Error(), "v.a -> v.b -> v.a") {
		t.Fatalf("expected A -> B -> A trace, got %q", err.Error())
	}

	// 3. Sequential reuse of the same action is NOT a cycle.
	calls := 0
	_, err := RunSequence(ctx, []StepSpec{
		{Kind: "record", Action: "task.create"},
		{Kind: "record", Action: "task.create"},
	}, SequenceOptions{
		CallerID: "v.batch",
		Invoker: func(_ context.Context, _ string, _ map[string]any) (any, error) {
			calls++
			return calls, nil
		},
	})
	if err != nil || calls != 2 {
		t.Fatalf("sequential reuse should succeed with 2 calls, got calls=%d err=%v", calls, err)
	}

	// 4. Max call depth guard for non-cyclic chains.
	var runChain func(context.Context, int) error
	runChain = func(c context.Context, n int) error {
		_, err := RunSequence(c, []StepSpec{{Kind: "record", Action: "next"}}, SequenceOptions{
			CallerID: "chain-" + string(rune('a'+n)),
			MaxDepth: 3,
			Invoker: func(sc context.Context, _ string, _ map[string]any) (any, error) {
				return nil, runChain(sc, n+1)
			},
		})
		return err
	}
	if err := runChain(ctx, 0); !errors.Is(err, ErrMaxCallDepth) {
		t.Fatalf("expected ErrMaxCallDepth, got %v", err)
	}
}

func TestPipelineSupportsTypedDollarVariablesAndCycleGuard(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	task, err := st.Create(ctx, "task", "task-var-1", map[string]any{
		"title":  "Typed Pipeline Task",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	_, err = st.Create(ctx, "pipeline", "pipe-typed", map[string]any{
		"title": "Typed Vars Pipeline",
		"steps": []map[string]any{
			{"id": "s1", "name": "Create note", "kind": "record", "action": "note.create", "args": map[string]any{"title": "From $task.title", "taskId": "$task.id"}},
			{"id": "s2", "name": "Echo last id", "kind": "shell", "command": "echo NOTE:$last.id:$task.status"},
			{"id": "s3", "name": "Verify output", "kind": "gate", "expect": "NOTE:doc-created-1:todo"},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	eng := NewEngine(st, nil, func(_ context.Context, actionID string, args map[string]any) (any, error) {
		if actionID == "note.create" {
			if args["taskId"] != "task-var-1" || args["title"] != "From Typed Pipeline Task" {
				t.Errorf("unexpected expanded record args: %+v", args)
			}
			return domain.Record{ID: "doc-created-1", Kind: "document", Props: map[string]any{"title": args["title"]}}, nil
		}
		return nil, nil
	})
	runRec, err := eng.RunForTask(ctx, "pipe-typed", task.ID)
	if err != nil {
		t.Fatalf("RunForTask: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed run, got %+v", runRec)
	}

	// Self-recursive pipeline invocation must trigger ErrCycleDetected.
	_, err = st.Create(ctx, "pipeline", "pipe-loop", map[string]any{
		"title": "Recursive Pipeline",
		"steps": []map[string]any{
			{"id": "s1", "name": "Recurse", "kind": "record", "action": "pipeline.run", "args": map[string]any{"id": "pipe-loop"}},
		},
	})
	if err != nil {
		t.Fatalf("create loop pipeline: %v", err)
	}
	var loopErr error
	eng.SetInvoker(func(c context.Context, actionID string, args map[string]any) (any, error) {
		if actionID == "pipeline.run" {
			r, rerr := eng.RunForTask(c, args["id"].(string), "")
			loopErr = rerr
			return r, rerr
		}
		return nil, nil
	})
	loopRun, err := eng.RunForTask(ctx, "pipe-loop", "")
	if err != nil {
		t.Fatalf("outer RunForTask: %v", err)
	}
	if loopRun.StringProp("status") != "failed" {
		t.Fatalf("expected failed run on recursive pipeline, got %q", loopRun.StringProp("status"))
	}
	if !errors.Is(loopErr, ErrCycleDetected) {
		t.Fatalf("expected inner cycle error ErrCycleDetected, got %v", loopErr)
	}
}

func TestRunSequenceConcurrentRace(t *testing.T) {
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := RunSequence(ctx, []StepSpec{
				{Kind: "record", Action: "echo", Args: map[string]any{"n": "$args.n"}},
				{Kind: "record", Action: "double", Args: map[string]any{"prev": "$last"}},
			}, SequenceOptions{
				CallerID: "verb.concurrent",
				Scope:    Scope{Args: map[string]any{"n": idx}},
				Invoker: func(_ context.Context, actionID string, args map[string]any) (any, error) {
					if actionID == "echo" {
						return args["n"].(int), nil
					}
					return args["prev"].(int) * 2, nil
				},
			})
			if err != nil {
				t.Errorf("goroutine %d failed: %v", idx, err)
				return
			}
			if got, ok := res.Last.(int); !ok || got != idx*2 {
				t.Errorf("goroutine %d: got %v, want %d", idx, res.Last, idx*2)
			}
		}(i)
	}
	wg.Wait()
}

func TestStepComposerFoundation(t *testing.T) {
	if kinds := ComposerStepKinds(); len(kinds) != 4 {
		t.Fatalf("expected 4 step kinds, got %d", len(kinds))
	}
	spec := catalog.ActionSpec{
		ID:          "task.pick_status",
		Title:       "Set Task Status",
		Description: "Update status",
		Tier:        "atomic",
		Params: []catalog.ParamSpec{
			{Name: "id", Type: "ref", TargetKind: "task", Required: true},
			{Name: "status", Type: "string", Required: true},
		},
	}
	choices := ComposerActionChoices([]catalog.ActionSpec{spec})
	if len(choices) != 1 || choices[0].ActionID != "task.pick_status" {
		t.Fatalf("unexpected composer choices: %+v", choices)
	}

	step1 := BuildActionStep(spec, map[string]any{"status": "done"})
	if step1.Args["id"] != "$task.id" || step1.Args["status"] != "done" {
		t.Fatalf("unexpected suggested/overridden args: %+v", step1.Args)
	}
	step2 := BuildShellStep("Run tests", "go test ./...")

	var list []StepSpec
	list = AppendStep(list, step1)
	list = AppendStep(list, step1) // duplicate ID should be deduplicated automatically
	list = InsertStep(list, 1, step2)
	if len(list) != 3 || list[0].ID == list[2].ID {
		t.Fatalf("expected unique step IDs after append+insert: %+v", list)
	}
	list = MoveStep(list, 1, 0)
	if list[0].Kind != "shell" {
		t.Fatalf("expected moved shell step at index 0, got %+v", list[0])
	}
	list = RemoveStep(list, 2)
	if len(list) != 2 {
		t.Fatalf("expected 2 steps after remove, got %d", len(list))
	}

	if sum := FormatStepSummary(step1); !strings.Contains(sum, "task.pick_status") || !strings.Contains(sum, "id=$task.id") {
		t.Fatalf("unexpected step summary: %q", sum)
	}
	if vars := VariableSuggestions("task", "$last"); len(vars) == 0 {
		t.Fatal("expected filtered variable suggestions")
	}

	// Validation catches empty list, missing action, missing command, and self-cycle.
	if issues := ValidateSteps(nil); len(issues) == 0 || issues[0].Code != "empty_steps" {
		t.Fatalf("expected empty_steps issue, got %+v", issues)
	}
	issues := ValidateVerbSteps("custom.loop", []StepSpec{
		{ID: "a", Kind: "record", Action: "custom.loop"},
		{ID: "b", Kind: "shell", Command: ""},
	})
	if len(issues) != 2 || issues[0].Code != "self_cycle" || issues[1].Code != "missing_command" {
		t.Fatalf("unexpected validation issues: %+v", issues)
	}
}
