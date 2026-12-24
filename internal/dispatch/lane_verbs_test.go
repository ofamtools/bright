package dispatch_test

import (
	"context"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/store"
)

func TestLaneVerbsCreateSublaneClaimStatusAttach(t *testing.T) {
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

	task, err := st.Create(ctx, "task", "task-4d", map[string]any{"title": "Ship Wave 4D"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	orchPane, err := st.Create(ctx, "pane", "pane-orch-4d", map[string]any{"title": "Orchestrator 4D"})
	if err != nil {
		t.Fatalf("create orch pane: %v", err)
	}
	workerPane, err := st.Create(ctx, "pane", "pane-worker-4d", map[string]any{"title": "Worker 4D"})
	if err != nil {
		t.Fatalf("create worker pane: %v", err)
	}
	doc, err := st.Create(ctx, "document", "doc-dossier-4d", map[string]any{
		"title": "Wave 4D Dossier",
		"body":  "Design & verification notes for Wave 4D.",
	})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// 1. lane.create auto-defaults orchestratorPaneId from $BRIGHT_PANE_ID and wires task & pane links!
	t.Setenv("BRIGHT_PANE_ID", orchPane.ID)
	createRes, err := disp.DispatchLaneVerb(ctx, "lane.create", map[string]any{
		"id":      "lane-root-4d",
		"title":   "Wave 4D Root",
		"taskId":  task.ID,
		"wave":    "wave-4d",
		"feature": "pipeline-hooks",
	})
	if err != nil {
		t.Fatalf("lane.create: %v", err)
	}
	rootLane, ok := createRes.Data.(domain.Record)
	if !ok {
		t.Fatalf("expected domain.Record data, got %T", createRes.Data)
	}
	if rootLane.StringProp("orchestratorPaneId") != orchPane.ID {
		t.Fatalf("orchestratorPaneId = %q, want %q", rootLane.StringProp("orchestratorPaneId"), orchPane.ID)
	}
	if !hasEdge(t, st, rootLane.Ref(), "tracks", task.Ref()) {
		t.Fatal("expected lane -[tracks]-> task relation")
	}
	if !hasEdge(t, st, orchPane.Ref(), dispatch.EdgeOrchestrates, rootLane.Ref()) {
		t.Fatal("expected orchPane -[orchestrates]-> rootLane relation")
	}

	// 2. lane.sublane inherits taskId, orchestratorPaneId, wave, feature from parentId!
	subRes, err := disp.DispatchLaneVerb(ctx, "lane.sublane", map[string]any{
		"id":       "lane-sub-4d",
		"parentId": rootLane.ID,
		"title":    "Contract Hooks Sublane",
	})
	if err != nil {
		t.Fatalf("lane.sublane: %v", err)
	}
	subLane := subRes.Data.(domain.Record)
	if subLane.StringProp("parentId") != rootLane.ID ||
		subLane.StringProp("taskId") != task.ID ||
		subLane.StringProp("orchestratorPaneId") != orchPane.ID ||
		subLane.StringProp("wave") != "wave-4d" ||
		subLane.StringProp("feature") != "pipeline-hooks" {
		t.Fatalf("sublane did not inherit parent fields cleanly: %+v", subLane.Props)
	}
	if !hasEdge(t, st, subLane.Ref(), dispatch.EdgeChildOf, rootLane.Ref()) {
		t.Fatal("expected sublane -[child_of]-> rootLane relation")
	}

	// 3. lane.claim defaults paneId from $BRIGHT_PANE_ID and wires lane.paneId + pane.laneId + claims relation!
	t.Setenv("BRIGHT_PANE_ID", workerPane.ID)
	claimRes, err := disp.DispatchLaneVerb(ctx, "lane.claim", map[string]any{
		"id": subLane.ID,
	})
	if err != nil {
		t.Fatalf("lane.claim: %v", err)
	}
	claimed := claimRes.Data.(domain.Record)
	if claimed.StringProp("paneId") != workerPane.ID {
		t.Fatalf("claimed lane.paneId = %q, want %q", claimed.StringProp("paneId"), workerPane.ID)
	}
	gotWorker, err := st.Get(ctx, workerPane.Ref())
	if err != nil {
		t.Fatalf("reload worker pane: %v", err)
	}
	if gotWorker.StringProp("laneId") != subLane.ID {
		t.Fatalf("worker pane.laneId = %q, want %q", gotWorker.StringProp("laneId"), subLane.ID)
	}
	if !hasEdge(t, st, workerPane.Ref(), dispatch.EdgeClaims, subLane.Ref()) {
		t.Fatal("expected workerPane -[claims]-> subLane relation")
	}
	if !hasEdge(t, st, workerPane.Ref(), dispatch.EdgeWorksOn, rootLane.Ref()) {
		t.Fatal("expected workerPane -[works_on]-> rootLane rollup via syncLanePaneGraph")
	}

	// 4. lane.status updates laneStatus + optional summary!
	statusRes, err := disp.DispatchLaneVerb(ctx, "lane.status", map[string]any{
		"id":         subLane.ID,
		"laneStatus": "review",
		"summary":    "All contract hook unit tests passing.",
	})
	if err != nil {
		t.Fatalf("lane.status: %v", err)
	}
	updated := statusRes.Data.(domain.Record)
	if updated.StringProp("laneStatus") != "review" || updated.StringProp("summary") != "All contract hook unit tests passing." {
		t.Fatalf("unexpected lane.status result: %+v", updated.Props)
	}

	// 5. lane.attach relates dossier document via default edge "plan" and custom ref + edge!
	if _, err := disp.DispatchLaneVerb(ctx, "lane.attach", map[string]any{
		"id":    subLane.ID,
		"docId": doc.ID,
	}); err != nil {
		t.Fatalf("lane.attach docId: %v", err)
	}
	if !hasEdge(t, st, subLane.Ref(), "plan", doc.Ref()) {
		t.Fatal("expected subLane -[plan]-> doc relation")
	}
	reloadedDoc, _ := st.Get(ctx, doc.Ref())
	if reloadedDoc.StringProp("laneId") != subLane.ID {
		t.Fatalf("expected attached document laneId=%q, got %q", subLane.ID, reloadedDoc.StringProp("laneId"))
	}

	if _, err := disp.DispatchLaneVerb(ctx, "lane.attach", map[string]any{
		"id":   rootLane.ID,
		"ref":  "document:" + doc.ID,
		"edge": "dossier",
	}); err != nil {
		t.Fatalf("lane.attach ref+edge: %v", err)
	}
	if !hasEdge(t, st, rootLane.Ref(), "dossier", doc.Ref()) {
		t.Fatal("expected rootLane -[dossier]-> doc relation")
	}
}
