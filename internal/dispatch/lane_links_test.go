package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

func hasEdge(t *testing.T, st *store.Store, from domain.Ref, edge string, to domain.Ref) bool {
	t.Helper()
	rels, err := st.Related(context.Background(), from, edge)
	if err != nil {
		t.Fatalf("Related(%s, %s): %v", from, edge, err)
	}
	for _, r := range rels {
		if r.From == from && r.Edge == edge && r.To == to {
			return true
		}
	}
	return false
}

func TestLaneOrchestratorAndManyToManyPaneRollup(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)

	// Verify schema props exist for lane, pane, and turn (zero required fields).
	for kind, wantProp := range map[string]string{
		"lane": "orchestratorPaneId",
		"pane": "laneId",
		"turn": "laneId",
	} {
		nRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatalf("get noun:%s: %v", kind, err)
		}
		if _, ok := nRec.NounSchema().PropertySpec(wantProp); !ok {
			t.Fatalf("noun:%s missing property %q", kind, wantProp)
		}
	}

	// Create orchestrator pane and root lane.
	orchPane, err := st.Create(ctx, "pane", "pane-orch", map[string]any{"title": "Orchestrator"})
	if err != nil {
		t.Fatalf("create orch pane: %v", err)
	}
	rootRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "lane",
		"id":    "lane-root",
		"title": "Root Workstream",
		"props": map[string]any{
			"laneStatus":         "running",
			"orchestratorPaneId": orchPane.ID,
		},
	})
	if err != nil {
		t.Fatalf("create root lane: %v", err)
	}
	// Root lane has orchestratorPaneId but no worker paneId yet -> soft warning only about paneId, never an error.
	if len(rootRes.Warnings) != 1 || !strings.Contains(rootRes.Warnings[0], "paneId") {
		t.Fatalf("root lane warnings = %v, want single paneId soft warning", rootRes.Warnings)
	}
	// Orchestrator pane gets laneId populated to root lane when blank.
	gotOrch, _ := st.Get(ctx, orchPane.Ref())
	if gotOrch.StringProp("laneId") != "lane-root" {
		t.Fatalf("orch pane laneId = %q, want lane-root", gotOrch.StringProp("laneId"))
	}

	// Create two child lanes without explicitly repeating orchestratorPaneId -> both inherit it from root.
	child1Res, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "lane",
		"id":    "lane-child-1",
		"title": "Slice A",
		"props": map[string]any{
			"laneStatus": "planned",
			"parentId":   "lane-root",
		},
	})
	if err != nil {
		t.Fatalf("create child 1: %v", err)
	}
	child1 := child1Res.Data.(domain.Record)
	if child1.StringProp("orchestratorPaneId") != orchPane.ID {
		t.Fatalf("child1 orchestratorPaneId = %q, want %q", child1.StringProp("orchestratorPaneId"), orchPane.ID)
	}

	child2Res, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "lane",
		"id":    "lane-child-2",
		"title": "Slice B",
		"props": map[string]any{
			"laneStatus": "planned",
			"parentId":   "lane-root",
		},
	})
	if err != nil {
		t.Fatalf("create child 2: %v", err)
	}
	child2 := child2Res.Data.(domain.Record)
	if child2.StringProp("orchestratorPaneId") != orchPane.ID {
		t.Fatalf("child2 orchestratorPaneId = %q, want %q", child2.StringProp("orchestratorPaneId"), orchPane.ID)
	}

	// Spawn two worker panes on the two child lanes with $MABUCHII_PANE_ID = pane-orch.
	t.Setenv("MABUCHII_PANE_ID", orchPane.ID)
	w1Res, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude",
		"title":   "Worker 1",
		"laneId":  child1.ID,
		"prompt":  "Implement Slice A",
	})
	if err != nil {
		t.Fatalf("spawn worker 1: %v", err)
	}
	if len(w1Res.Warnings) != 0 {
		t.Fatalf("expected 0 warnings when laneId provided, got %v", w1Res.Warnings)
	}
	w1 := w1Res.Data.(domain.Record)

	w2Res, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "codex",
		"title":   "Worker 2",
		"laneId":  child2.ID,
	})
	if err != nil {
		t.Fatalf("spawn worker 2: %v", err)
	}
	w2 := w2Res.Data.(domain.Record)

	// Verify both workers know their lane AND their orchestrator (parentId + child_of).
	for _, tc := range []struct {
		worker domain.Record
		laneID string
	}{
		{w1, child1.ID},
		{w2, child2.ID},
	} {
		got, _ := st.Get(ctx, tc.worker.Ref())
		if got.StringProp("laneId") != tc.laneID {
			t.Errorf("worker %s laneId = %q, want %q", got.ID, got.StringProp("laneId"), tc.laneID)
		}
		if got.StringProp("parentId") != orchPane.ID {
			t.Errorf("worker %s parentId = %q, want %q", got.ID, got.StringProp("parentId"), orchPane.ID)
		}
		if !hasEdge(t, st, got.Ref(), dispatch.EdgeChildOf, orchPane.Ref()) {
			t.Errorf("missing %s -[child_of]-> %s", got.Ref(), orchPane.Ref())
		}
		// Many-to-many: worker is linked to BOTH its child lane AND the root lane!
		if !hasEdge(t, st, got.Ref(), dispatch.EdgeWorksOn, domain.Ref{Kind: "lane", ID: tc.laneID}) {
			t.Errorf("missing %s -[works_on]-> lane:%s", got.Ref(), tc.laneID)
		}
		if !hasEdge(t, st, got.Ref(), dispatch.EdgeWorksOn, domain.Ref{Kind: "lane", ID: "lane-root"}) {
			t.Errorf("missing root roll-up %s -[works_on]-> lane:lane-root", got.Ref())
		}
		// Child lane has paneId auto-populated from spawned worker!
		gotLane, _ := st.Get(ctx, domain.Ref{Kind: "lane", ID: tc.laneID})
		if gotLane.StringProp("paneId") != got.ID {
			t.Errorf("lane %s paneId = %q, want %q", tc.laneID, gotLane.StringProp("paneId"), got.ID)
		}
	}

	// Verify orchestrator pane relates to root AND both child lanes.
	for _, lid := range []string{"lane-root", child1.ID, child2.ID} {
		if !hasEdge(t, st, orchPane.Ref(), dispatch.EdgeOrchestrates, domain.Ref{Kind: "lane", ID: lid}) {
			t.Errorf("missing %s -[orchestrates]-> lane:%s", orchPane.Ref(), lid)
		}
	}

	// Initial prompt turn on worker 1 carries laneId.
	turns, _ := st.List(ctx, domain.Query{Kind: "turn"})
	if len(turns) != 1 || turns[0].StringProp("laneId") != child1.ID {
		t.Fatalf("expected initial turn with laneId=%q, got %+v", child1.ID, turns)
	}

	// Summary/turn helpers see lanes from orchestratorPaneId too.
	activeForOrch := workers.FindActiveLanesForTurn(ctx, st, "", orchPane.ID, "")
	if len(activeForOrch) != 3 {
		t.Fatalf("FindActiveLanesForTurn(orch) = %v, want all 3 lanes", activeForOrch)
	}
}

func TestLateOrchestratorPropagationAndRelationSync(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)

	// Create root + child + worker BEFORE orchestratorPaneId is set.
	_, _ = disp.Execute(ctx, "record.create", map[string]any{"kind": "lane", "id": "root-late", "title": "Root"})
	_, _ = disp.Execute(ctx, "record.create", map[string]any{
		"kind": "lane", "id": "sub-late", "title": "Sub",
		"props": map[string]any{"parentId": "root-late"},
	})
	_, _ = st.Create(ctx, "pane", "pane-worker", map[string]any{"title": "Worker"})
	_, _ = st.Create(ctx, "pane", "pane-boss", map[string]any{"title": "Boss"})

	// Connect worker to child via relation.add -> auto-populates pane.laneId, lane.paneId, and rolls up to root!
	if _, err := disp.Execute(ctx, "relation.add", map[string]any{
		"fromKind": "pane", "fromId": "pane-worker",
		"edge":   dispatch.EdgeWorksOn,
		"toKind": "lane", "toId": "sub-late",
	}); err != nil {
		t.Fatalf("relation.add worker: %v", err)
	}
	gotSub, _ := st.Get(ctx, domain.Ref{Kind: "lane", ID: "sub-late"})
	if gotSub.StringProp("paneId") != "pane-worker" {
		t.Fatalf("sub-late paneId = %q, want pane-worker", gotSub.StringProp("paneId"))
	}
	gotWorker, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-worker"})
	if gotWorker.StringProp("laneId") != "sub-late" {
		t.Fatalf("pane-worker laneId = %q, want sub-late", gotWorker.StringProp("laneId"))
	}
	if !hasEdge(t, st, gotWorker.Ref(), dispatch.EdgeWorksOn, domain.Ref{Kind: "lane", ID: "root-late"}) {
		t.Fatalf("expected relation.add to roll up works_on edge to root-late")
	}

	// Now set orchestratorPaneId on root -> propagates downward to sub-late AND links pane-worker -> pane-boss!
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "lane", "id": "root-late", "key": "orchestratorPaneId", "value": "pane-boss",
	}); err != nil {
		t.Fatalf("set root orchestratorPaneId: %v", err)
	}
	gotSub, _ = st.Get(ctx, domain.Ref{Kind: "lane", ID: "sub-late"})
	if gotSub.StringProp("orchestratorPaneId") != "pane-boss" {
		t.Fatalf("sub-late orchestratorPaneId = %q, want pane-boss", gotSub.StringProp("orchestratorPaneId"))
	}
	gotWorker, _ = st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-worker"})
	if gotWorker.StringProp("parentId") != "pane-boss" {
		t.Fatalf("pane-worker parentId = %q, want pane-boss", gotWorker.StringProp("parentId"))
	}
	if !hasEdge(t, st, gotWorker.Ref(), dispatch.EdgeChildOf, domain.Ref{Kind: "pane", ID: "pane-boss"}) {
		t.Fatalf("expected pane-worker -[child_of]-> pane-boss")
	}
}

func TestSoftWarningsNeverBlockAndRespectOptOut(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)

	// 1. Creating a bare lane succeeds (no required fields) with soft warnings for paneId & orchestratorPaneId.
	res, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind": "lane", "id": "lane-bare", "title": "Bare Lane",
	})
	if err != nil {
		t.Fatalf("bare lane create should never fail: %v", err)
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("bare lane warnings = %v, want 2 (paneId + orchestratorPaneId)", res.Warnings)
	}

	// 2. Starting a lane (laneStatus=running) without paneId/orchestratorPaneId still succeeds + warns.
	startRes, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "lane", "id": "lane-bare", "key": "laneStatus", "value": "running",
	})
	if err != nil {
		t.Fatalf("start bare lane should never fail: %v", err)
	}
	if len(startRes.Warnings) != 2 {
		t.Fatalf("start bare lane warnings = %v, want 2", startRes.Warnings)
	}

	// 3. Spawning a pane without laneId succeeds + emits soft warning.
	spawnRes, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude", "title": "Unlinked Agent",
	})
	if err != nil {
		t.Fatalf("pane.spawn without laneId should never fail: %v", err)
	}
	if len(spawnRes.Warnings) != 1 || !strings.Contains(spawnRes.Warnings[0], "laneId") {
		t.Fatalf("pane.spawn warnings = %v, want 1 laneId soft warning", spawnRes.Warnings)
	}

	// 4. Quick pane.run_shell does NOT nag with a laneId warning.
	shellRes, err := disp.Execute(ctx, "pane.run_shell", map[string]any{
		"command": "echo hi",
	})
	if err != nil {
		t.Fatalf("pane.run_shell: %v", err)
	}
	if len(shellRes.Warnings) != 0 {
		t.Fatalf("pane.run_shell warnings = %v, want 0", shellRes.Warnings)
	}

	// 5. Setting agent.lane_soft_warnings=false disables soft warnings cleanly.
	_, err = disp.Execute(ctx, "record.set", map[string]any{
		"kind": "setting", "id": "agent.lane_soft_warnings", "key": "value", "value": false,
	})
	if err != nil {
		t.Fatalf("disable soft warnings setting: %v", err)
	}
	quietRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind": "lane", "id": "lane-quiet", "title": "Quiet Lane",
	})
	if err != nil {
		t.Fatalf("quiet lane create: %v", err)
	}
	if len(quietRes.Warnings) != 0 {
		t.Fatalf("expected 0 warnings when agent.lane_soft_warnings=false, got %v", quietRes.Warnings)
	}
}

func TestMuxSpawnInjectsBrightLaneID(t *testing.T) {
	m := mux.New(nil)
	defer m.StopAll()

	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-env-lane",
		Title:   "Lane Env",
		Harness: "shell",
		Command: "true",
		LaneID:  "lane-env-42",
		Cwd:     t.TempDir(),
		Cols:    80,
		Rows:    20,
	})
	if err != nil {
		t.Fatalf("mux.Spawn: %v", err)
	}
	if info.LaneID != "lane-env-42" {
		t.Fatalf("PaneInfo.LaneID = %q, want lane-env-42", info.LaneID)
	}
}
