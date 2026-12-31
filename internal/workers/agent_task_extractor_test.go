package workers

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func agentTaskTurn(t *testing.T, st *store.Store, harness, prompt, answer string) domain.Record {
	t.Helper()
	turn, err := st.Create(t.Context(), "turn", "", agentTurn(map[string]any{
		"harness": harness, "prompt": prompt, "response": answer, "title": prompt,
		"status": "answered", domain.OverByProp: domain.OverByAgent, "paneId": "p", "taskId": "t", "projectId": "pr", "laneId": "l",
	}))
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func TestAgentTaskExtractorFollowUp(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()
	first := agentTaskTurn(t, st, "claude", "Fix Quick Add", "Working on it")
	before, err := st.RecordHistory(ctx, first.Ref(), 0)
	if err != nil {
		t.Fatal(err)
	}
	run := func(want int, expected, output string) {
		t.Helper()
		e := NewAgentTaskExtractor(st)
		e.SetAsker(func(_ context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
			if want == 0 || req.Scope != domain.AIAgentTasks || !strings.Contains(req.Prompt, expected) {
				t.Fatalf("unexpected call: %+v", req)
			}
			return AgentSummaryResponse{Stdout: output}, nil
		})
		if got, err := e.Round(ctx, time.Now()); err != nil || got != want {
			t.Fatalf("handled %d turns, want %d: %v", got, want, err)
		}
	}
	run(1, "Fix Quick Add", `{"tasks":[{"exchange":1,"n":0,"group":"a","title":"Quick Add","request":"Fix Quick Add","highlight":"Quick Add","status":"working","update":"Working on it"}]}`)
	after, err := st.RecordHistory(ctx, first.Ref(), 0)
	if err != nil || len(after) != len(before) {
		t.Fatalf("marker added history: %d to %d, %v", len(before), len(after), err)
	}
	second := agentTaskTurn(t, st, "claude", "Include the picker", "Fixed both")
	run(1, "Fix Quick Add", `{"tasks":[{"exchange":1,"n":1,"title":"Quick Add","request":"Fix Quick Add including the picker","highlight":"Fixed both","status":"done","update":"Fixed both"}]}`)
	run(0, "", "")
	tasks := ListKind(ctx, st, "agent_task")
	if len(tasks) != 1 {
		t.Fatalf("got %d tasks", len(tasks))
	}
	task := tasks[0]
	ev, updates := domain.ParseAgentTaskEvidence(task), domain.ParseAgentTaskUpdates(task)
	if len(ev) != 2 || len(updates) != 2 || ev[0].Prompt != "Fix Quick Add" || ev[1].Part == nil || ev[1].Part.In != "response" || updates[0].TurnID != first.ID || updates[1].TurnID != second.ID {
		t.Fatalf("evidence %+v updates %+v", ev, updates)
	}
	for key, want := range map[string]string{"agentStatus": "done", "lastTurnId": second.ID, "paneId": "p", "taskId": "t", "projectId": "pr", "laneId": "l", "request": "Fix Quick Add including the picker"} {
		if task.StringProp(key) != want {
			t.Errorf("%s = %q, want %q", key, task.StringProp(key), want)
		}
	}
	if links, err := st.Related(ctx, task.Ref(), "from_turn"); err != nil || len(links) != 2 {
		t.Fatalf("links: %v, %v", links, err)
	}
	totals, err := st.AICallTotals(ctx, time.Now().Add(-time.Hour))
	if err != nil || totals[domain.AIAgentTasks].Today != 2 {
		t.Fatalf("calls: %+v, %v", totals, err)
	}
}

func TestAgentTaskExtractorSkipsNonWorkAndDisabled(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()
	e := NewAgentTaskExtractor(st)
	calls := 0
	e.SetAsker(func(_ context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		calls++
		if strings.Contains(req.Prompt, "pwd") || !strings.Contains(req.Prompt, "Hello") {
			t.Fatalf("unexpected exchanges: %s", req.Prompt)
		}
		return AgentSummaryResponse{Stdout: `{"tasks":[]}`}, nil
	})
	agentTaskTurn(t, st, "shell", "pwd", "/tmp")
	agentTaskTurn(t, st, "claude", "ok", "Thanks")
	agentTaskTurn(t, st, "claude", "Hello", "Hi")
	for _, want := range []int{1, 0} {
		if got, err := e.Round(ctx, time.Now()); err != nil || got != want {
			t.Fatalf("handled %d, want %d: %v", got, want, err)
		}
	}
	setSummarySetting(t, st, domain.AgentTasksAutoExtractSetting, false)
	agentTaskTurn(t, st, "claude", "Build a picker", "Done")
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 0 || calls != 1 || len(ListKind(ctx, st, "agent_task")) != 0 {
		t.Fatalf("handled %d, calls %d, error %v", got, calls, err)
	}
}

func TestAgentTaskExtractorInheritsTurnUnread(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()
	readTurn, err := st.Create(ctx, "turn", "", agentTurn(map[string]any{
		"harness": "claude", "prompt": "Live chat fix", "response": "Fixed it", "title": "Live chat fix",
		"status": "answered", domain.OverByProp: domain.OverByAgent, "paneId": "p", "unread": false,
	}))
	if err != nil {
		t.Fatal(err)
	}
	unreadTurn, err := st.Create(ctx, "turn", "", agentTurn(map[string]any{
		"harness": "claude", "prompt": "Async fix", "response": "Done async", "title": "Async fix",
		"status": "answered", domain.OverByProp: domain.OverByAgent, "paneId": "p2", "unread": true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	e := NewAgentTaskExtractor(st)
	e.SetAsker(func(_ context.Context, _ AgentSummaryRequest) (AgentSummaryResponse, error) {
		return AgentSummaryResponse{Stdout: `{"tasks":[` +
			`{"exchange":1,"n":0,"group":"a","title":"Live chat","request":"Live chat fix","highlight":"Live chat fix","status":"done","update":"Fixed it"},` +
			`{"exchange":2,"n":0,"group":"b","title":"Async work","request":"Async fix","highlight":"Async fix","status":"done","update":"Done async"}` +
			`]}`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 2 {
		t.Fatalf("handled %d turns, want 2: %v", got, err)
	}
	byTurn := map[string]domain.Record{}
	for _, rec := range ListKind(ctx, st, "agent_task") {
		byTurn[rec.StringProp("lastTurnId")] = rec
	}
	if rec, ok := byTurn[readTurn.ID]; !ok || rec.BoolProp("unread") {
		t.Errorf("agent_task from already-read turn should have unread=false, got ok=%v props=%+v", ok, rec.Props)
	}
	if rec, ok := byTurn[unreadTurn.ID]; !ok || !rec.BoolProp("unread") {
		t.Errorf("agent_task from unread turn should have unread=true, got ok=%v props=%+v", ok, rec.Props)
	}
}

func TestAgentTaskExtractorOwnerTurnsOnlyFilter(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()

	_, _ = st.Create(ctx, "pane", "p-owner", map[string]any{"title": "My pane", "harness": "claude"})
	_, _ = st.Create(ctx, "pane", "p-pipe", map[string]any{"title": "Repair v0.3.420", "harness": "claude", "runId": "run-99"})

	makeTurn := func(paneID, prompt, answer, initiatedBy string) domain.Record {
		t.Helper()
		props := map[string]any{
			"harness": "claude", "prompt": prompt, "response": answer, "title": prompt,
			"status": "answered", domain.OverByProp: domain.OverByAgent, "paneId": paneID,
		}
		if initiatedBy != "" {
			props["initiatedBy"] = initiatedBy
		}
		rec, err := st.Create(ctx, "turn", "", agentTurn(props))
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}

	ownerTurn := makeTurn("p-owner", "Add keyboard shortcut", "Added it", domain.TurnInitiatedByOwner)
	pipeTurn := makeTurn("p-owner", "Automated pipeline review", "Reviewed", domain.TurnInitiatedByPipeline)
	agentTurnRec := makeTurn("p-owner", "Peer agent ping", "Ack", domain.TurnInitiatedByAgent)
	sysTurn := makeTurn("p-owner", "System digest", "OK", domain.TurnInitiatedBySystem)
	legacyAutoTurn := makeTurn("p-pipe", "Legacy automated repair", "Repaired", "")

	// Default: agent_tasks.owner_turns_only = true -> only ownerTurn is sent to the helper.
	e := NewAgentTaskExtractor(st)
	var seenPrompts []string
	e.SetAsker(func(_ context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		seenPrompts = append(seenPrompts, req.Prompt)
		return AgentSummaryResponse{Stdout: `{"tasks":[]}`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 1 {
		t.Fatalf("owner_turns_only=true handled %d turns, want 1: %v", got, err)
	}
	if len(seenPrompts) != 1 || !strings.Contains(seenPrompts[0], "Add keyboard shortcut") {
		t.Fatalf("expected only owner turn prompt, got %+v", seenPrompts)
	}
	for _, forbidden := range []string{"Automated pipeline review", "Peer agent ping", "System digest", "Legacy automated repair"} {
		if strings.Contains(seenPrompts[0], forbidden) {
			t.Errorf("non-owner turn %q leaked into extraction prompt", forbidden)
		}
	}
	// Skipped turns remain inspectable in the store.
	for _, id := range []string{ownerTurn.ID, pipeTurn.ID, agentTurnRec.ID, sysTurn.ID, legacyAutoTurn.ID} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: id}); err != nil {
			t.Errorf("turn %s should remain inspectable: %v", id, err)
		}
	}

	// Opt-out: agent_tasks.owner_turns_only = false -> remaining 4 non-owner turns are extracted.
	setSummarySetting(t, st, domain.AgentTasksOwnerTurnsOnlySetting, false)
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 4 {
		t.Fatalf("owner_turns_only=false handled %d turns, want 4: %v", got, err)
	}
}

func TestAgentTaskExtractorHarnessAndModelPrecedence(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()

	// Seeded settings expose omp and pi as selectable harnesses.
	harnessSetting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksHarnessSetting})
	if err != nil {
		t.Fatalf("missing %s: %v", domain.AgentTasksHarnessSetting, err)
	}
	opts := domain.RecordStringSlice(harnessSetting.Props["options"])
	for _, want := range []string{"auto", "omp", "pi"} {
		found := false
		for _, o := range opts {
			if o == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s options missing %q: %v", domain.AgentTasksHarnessSetting, want, opts)
		}
	}

	// Default agent_tasks.harness="auto" & agent_tasks.model="" fall back to topics.*.
	setSummarySetting(t, st, domain.TopicsHarnessSetting, "omp")
	setSummarySetting(t, st, domain.TopicsModelSetting, "sonnet")
	req := agentTaskRequest(ctx, st, "check")
	if req.Harness != "omp" || req.Model != "sonnet" {
		t.Fatalf("fallback to topics.*: got harness=%q model=%q, want omp/sonnet", req.Harness, req.Model)
	}

	// Explicit agent_tasks.harness overrides topics.harness while blank model still falls back.
	setSummarySetting(t, st, domain.AgentTasksHarnessSetting, "pi")
	req = agentTaskRequest(ctx, st, "check")
	if req.Harness != "pi" || req.Model != "sonnet" {
		t.Fatalf("harness override: got harness=%q model=%q, want pi/sonnet", req.Harness, req.Model)
	}

	// Explicit agent_tasks.model overrides topics.model.
	setSummarySetting(t, st, domain.AgentTasksModelSetting, "opus")
	req = agentTaskRequest(ctx, st, "check")
	if req.Harness != "pi" || req.Model != "opus" {
		t.Fatalf("harness+model override: got harness=%q model=%q, want pi/opus", req.Harness, req.Model)
	}

	// Setting agent_tasks.harness back to auto falls back to topics.harness while keeping agent_tasks.model.
	setSummarySetting(t, st, domain.AgentTasksHarnessSetting, "auto")
	req = agentTaskRequest(ctx, st, "check")
	if req.Harness != "omp" || req.Model != "opus" {
		t.Fatalf("auto harness with model override: got harness=%q model=%q, want omp/opus", req.Harness, req.Model)
	}
}

func TestAgentTaskExtractorUnifiedMyQuestionsAndTasks(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()

	workTurn := agentTaskTurn(t, st, "claude", "Add SessionStart prime hook", "Implemented the hook")
	qaTurn := agentTaskTurn(t, st, "claude", "How does Mabuchii discover builtin settings?", "It embeds internal/store/builtin_records/*.json.")

	e := NewAgentTaskExtractor(st)
	calls := 0
	e.SetAsker(func(_ context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		calls++
		if !strings.Contains(req.System, `"questions"`) {
			t.Errorf("expected unified system prompt mentioning questions, got:\n%s", req.System)
		}
		return AgentSummaryResponse{Stdout: `{
			"tasks": [
				{"exchange":1,"n":0,"group":"a","title":"SessionStart prime hook","request":"Add SessionStart prime hook","highlight":"SessionStart prime hook","status":"done","update":"Implemented the hook"}
			],
			"questions": [
				{"exchange":2,"title":"How does Mabuchii discover builtin settings?","answer":"- **Storage**: embeds ` + "`internal/store/builtin_records/*.json`" + `"}
			]
		}`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 2 {
		t.Fatalf("handled %d turns, want 2: %v", got, err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 single helper pass, got %d calls", calls)
	}

	tasks := ListKind(ctx, st, "agent_task")
	if len(tasks) != 1 || tasks[0].StringProp("lastTurnId") != workTurn.ID {
		t.Fatalf("unexpected agent_tasks: %+v", tasks)
	}
	questions := ListKind(ctx, st, "question")
	if len(questions) != 1 {
		t.Fatalf("got %d questions, want 1", len(questions))
	}
	q := questions[0]
	for key, want := range map[string]string{
		"title":        "How does Mabuchii discover builtin settings?",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "answered",
		"paneId":       "p",
		"taskId":       "t",
		"projectId":    "pr",
		"turnId":       qaTurn.ID,
		"source":       "auto_extractor",
	} {
		if q.StringProp(key) != want {
			t.Errorf("question.%s = %q, want %q", key, q.StringProp(key), want)
		}
	}
	if q.BoolProp("unread") {
		t.Errorf("my_question should have unread=false")
	}
	if domain.NeedsAnswer(q) {
		t.Errorf("my_question must never need answer")
	}
	if !strings.Contains(q.StringProp("answer"), "builtin_records") {
		t.Errorf("unexpected answer: %q", q.StringProp("answer"))
	}
	if links, err := st.Related(ctx, q.Ref(), "from_turn"); err != nil || len(links) != 1 || links[0].To != qaTurn.Ref() {
		t.Fatalf("expected from_turn link to %s, got %+v (%v)", qaTurn.ID, links, err)
	}
	totals, err := st.AICallTotals(ctx, time.Now().Add(-time.Hour))
	if err != nil || totals[domain.AIAgentTasks].Today != 1 {
		t.Fatalf("expected 1 AI call logged, got %+v (%v)", totals, err)
	}
}

func TestAgentTaskExtractorMyQuestionsDeduplication(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()

	tManual := agentTaskTurn(t, st, "claude", "Why is ratchets.json checked?", "It prevents uncontrolled package growth.")
	tSameTurn := agentTaskTurn(t, st, "claude", "Where do hook settings live?", "In builtin_records/hooks.json.")
	tFresh := agentTaskTurn(t, st, "claude", "What timeout does agenthook use?", "400ms for forwarding.")

	// Simulate manual `mabu question ask` (no turnId, different casing/spacing on same paneId).
	if _, err := st.Create(ctx, "question", "", map[string]any{
		"title":        "  why is   RATCHETS.JSON checked? ",
		"answer":       "Manual answer.",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "answered",
		"unread":       false,
		"paneId":       "p",
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate an existing my_question already linked to tSameTurn by turnId.
	if _, err := st.Create(ctx, "question", "", map[string]any{
		"title":        "Hook settings location?",
		"answer":       "Already logged for this turn.",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "answered",
		"unread":       false,
		"paneId":       "p",
		"turnId":       tSameTurn.ID,
	}); err != nil {
		t.Fatal(err)
	}

	e := NewAgentTaskExtractor(st)
	e.SetAsker(func(_ context.Context, _ AgentSummaryRequest) (AgentSummaryResponse, error) {
		return AgentSummaryResponse{Stdout: `{
			"tasks": [],
			"questions": [
				{"exchange":1,"title":"Why is ratchets.json checked?","answer":"Duplicate by normalized title"},
				{"exchange":2,"title":"Where do hook settings live?","answer":"Duplicate by turnId"},
				{"exchange":3,"title":"What timeout does agenthook use?","answer":"400ms for forwarding."},
				{"exchange":3,"title":"  what timeout does agenthook use? ","answer":"In-batch duplicate"}
			]
		}`}, nil
	})
	_ = tManual
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 3 {
		t.Fatalf("handled %d turns, want 3: %v", got, err)
	}

	questions := ListKind(ctx, st, "question")
	if len(questions) != 3 {
		t.Fatalf("got %d total questions (expected 2 pre-existing + 1 fresh = 3): %+v", len(questions), questions)
	}
	autoCount := 0
	for _, q := range questions {
		if q.StringProp("source") == "auto_extractor" {
			autoCount++
			if q.StringProp("turnId") != tFresh.ID {
				t.Errorf("unexpected auto-extracted turnId %q, want %q", q.StringProp("turnId"), tFresh.ID)
			}
		}
	}
	if autoCount != 1 {
		t.Errorf("got %d auto_extractor questions, want 1", autoCount)
	}
}

func TestAgentTaskExtractorMyQuestionsOptOutAndLegacyFormats(t *testing.T) {
	st := openSummaryTestStore(t)
	ctx := t.Context()

	// 1. Opt-out: agent_tasks.extract_my_questions = false skips question logging and uses task-only prompt.
	setSummarySetting(t, st, domain.AgentTasksExtractMyQuestionsSetting, false)
	agentTaskTurn(t, st, "claude", "How does opt-out work?", "Set extract_my_questions to false.")
	e := NewAgentTaskExtractor(st)
	e.SetAsker(func(_ context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		if strings.Contains(req.System, `"questions"`) {
			t.Errorf("opt-out system prompt should not request questions:\n%s", req.System)
		}
		return AgentSummaryResponse{Stdout: `{
			"tasks": [],
			"questions": [{"exchange":1,"title":"How does opt-out work?","answer":"Set extract_my_questions to false."}]
		}`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 1 {
		t.Fatalf("opt-out handled %d, want 1: %v", got, err)
	}
	if got := len(ListKind(ctx, st, "question")); got != 0 {
		t.Fatalf("opt-out created %d questions, want 0", got)
	}

	// 2. Re-enable and verify legacy bare task array + legacy task-only object + omitted-exchange question.
	setSummarySetting(t, st, domain.AgentTasksExtractMyQuestionsSetting, true)

	// Legacy bare array response.
	agentTaskTurn(t, st, "claude", "Fix bare array parsing", "Fixed")
	e.SetAsker(func(_ context.Context, _ AgentSummaryRequest) (AgentSummaryResponse, error) {
		return AgentSummaryResponse{Stdout: `[{"exchange":1,"n":0,"group":"a","title":"Bare array","request":"Fix bare array parsing","highlight":"Fix bare array parsing","status":"done","update":"Fixed"}]`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 1 {
		t.Fatalf("bare array handled %d, want 1: %v", got, err)
	}
	if got := len(ListKind(ctx, st, "agent_task")); got != 1 {
		t.Fatalf("bare array created %d agent_tasks, want 1", got)
	}

	// Question item omitting "exchange" defaults cleanly to the single turn.
	qaTurn := agentTaskTurn(t, st, "claude", "Which JSON file holds hooks settings?", "hooks.json")
	e.SetAsker(func(_ context.Context, _ AgentSummaryRequest) (AgentSummaryResponse, error) {
		return AgentSummaryResponse{Stdout: `{"tasks":[],"questions":[{"title":"Which JSON file holds hooks settings?","answer":"` + "`internal/store/builtin_records/hooks.json`" + `"}]}`}, nil
	})
	if got, err := e.Round(ctx, time.Now()); err != nil || got != 1 {
		t.Fatalf("omitted-exchange handled %d, want 1: %v", got, err)
	}
	qs := ListKind(ctx, st, "question")
	if len(qs) != 1 || qs[0].StringProp("turnId") != qaTurn.ID {
		t.Fatalf("omitted-exchange questions = %+v, want turnId %s", qs, qaTurn.ID)
	}
}
