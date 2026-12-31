package dispatch_test

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/store"
)

func TestAgentTaskVerbsParity(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	mcpSrv := mcp.NewServer(cat, disp)
	ctx := t.Context()

	// Verify 5-surface parity: Catalog, CLI noun+verb, MCP tool, unbound defaultKey (bindable).
	toolSet := map[string]bool{}
	for _, tl := range mcpSrv.Tools() {
		toolSet[tl.Name] = true
	}
	for _, verb := range []string{"create", "set_status", "add_update"} {
		id := "agent_task." + verb
		spec, ok := cat.Get(id)
		if !ok {
			t.Fatalf("missing catalog action %q", id)
		}
		if spec.DefaultKey != "" {
			t.Errorf("%s defaultKey = %q, want empty", id, spec.DefaultKey)
		}
		if found, ok := cat.FindByNounVerb("agent_task", verb); !ok || found.ID != id {
			t.Errorf("CLI lookup agent_task %s failed: ok=%v got=%q", verb, ok, found.ID)
		}
		if !toolSet[id] {
			t.Errorf("MCP tool %q missing", id)
		}
	}

	proj, _ := st.Create(ctx, "project", "proj-at", map[string]any{"title": "Proj"})
	task, _ := st.Create(ctx, "task", "task-at", map[string]any{"title": "Owner Task", "projectId": proj.ID})
	lane, _ := st.Create(ctx, "lane", "lane-at", map[string]any{"title": "Lane 1", "taskId": task.ID})
	pane, _ := st.Create(ctx, "pane", "pane-at", map[string]any{"title": "Pane 1", "taskId": task.ID, "laneId": lane.ID})
	turn, _ := st.Create(ctx, "turn", "turn-at", map[string]any{"title": "Turn 1", "paneId": pane.ID, "prompt": "Do it"})

	// 1. agent_task.create (default agentStatus = requested, inherits task/lane from pane when omitted)
	createRes, err := disp.Execute(ctx, "agent_task.create", map[string]any{
		"title":     "Ship lifecycle hook",
		"request":   "Advance handed_in tasks on release",
		"paneId":    pane.ID,
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("agent_task.create: %v", err)
	}
	created := createRes.Done.(domain.Record)
	if created.StringProp("agentStatus") != string(domain.AgentTaskRequested) {
		t.Errorf("initial agentStatus = %q, want requested", created.StringProp("agentStatus"))
	}
	if created.StringProp("taskId") != task.ID || created.StringProp("laneId") != lane.ID {
		t.Errorf("expected inherited taskId=%s laneId=%s, got taskId=%q laneId=%q", task.ID, lane.ID, created.StringProp("taskId"), created.StringProp("laneId"))
	}

	// 2. agent_task.set_status rejects invalid status
	if _, err := disp.Execute(ctx, "agent_task.set_status", map[string]any{"id": created.ID, "agentStatus": "bogus"}); err == nil || !strings.Contains(err.Error(), "invalid agentStatus") {
		t.Fatalf("expected invalid agentStatus error, got %v", err)
	}

	// 3. agent_task.set_status updates status + appends update & evidence
	setRes, err := disp.Execute(ctx, "agent_task.set_status", map[string]any{
		"id":          created.ID,
		"agentStatus": "working",
		"update":      "Started implementation",
		"evidence":    "Created release hook",
		"turnId":      turn.ID,
	})
	if err != nil {
		t.Fatalf("agent_task.set_status: %v", err)
	}
	afterSet := setRes.Done.(domain.Record)
	if afterSet.StringProp("agentStatus") != "working" || afterSet.StringProp("lastTurnId") != turn.ID {
		t.Errorf("after set_status props=%+v", afterSet.Props)
	}
	if updates := domain.ParseAgentTaskUpdates(afterSet); len(updates) != 1 || updates[0].Summary != "Started implementation" || updates[0].Status != domain.AgentTaskWorking {
		t.Errorf("updates after set_status = %+v", updates)
	}
	if ev := domain.ParseAgentTaskEvidence(afterSet); len(ev) != 1 || ev[0].Quote != "Created release hook" {
		t.Errorf("evidence after set_status = %+v", ev)
	}

	// 4. agent_task.add_update appends another update and optionally transitions status
	addRes, err := disp.Execute(ctx, "agent_task.add_update", map[string]any{
		"id":          created.ID,
		"update":      "Handed in branch for release",
		"agentStatus": "handed_in",
		"evidence":    "Queued branch feat/lifecycle",
	})
	if err != nil {
		t.Fatalf("agent_task.add_update: %v", err)
	}
	afterAdd := addRes.Done.(domain.Record)
	if afterAdd.StringProp("agentStatus") != "handed_in" {
		t.Errorf("agentStatus after add_update = %q, want handed_in", afterAdd.StringProp("agentStatus"))
	}
	if updates := domain.ParseAgentTaskUpdates(afterAdd); len(updates) != 2 || updates[1].Summary != "Handed in branch for release" {
		t.Errorf("updates after add_update = %+v", updates)
	}
	if ev := domain.ParseAgentTaskEvidence(afterAdd); len(ev) != 2 {
		t.Errorf("evidence count after add_update = %d, want 2", len(ev))
	}
}
