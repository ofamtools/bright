package dispatch

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func newCallerPaneTestEnv(t *testing.T) (*store.Store, *Dispatcher, domain.Record, domain.Record, domain.Record) {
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
	lane, err := st.Create(ctx, "lane", "lane-caller", map[string]any{"title": "Caller Lane", "laneStatus": "running"})
	if err != nil {
		t.Fatalf("create lane: %v", err)
	}
	pane, err := st.Create(ctx, "pane", "pane-caller", map[string]any{"title": "Caller Pane", "laneId": lane.ID, "harness": "claude"})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	turn, err := st.Create(ctx, "turn", "turn-caller", map[string]any{"title": "Turn 1", "paneId": pane.ID})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	disp := New(st, catalog.NewDefault(), nil, nil)
	return st, disp, pane, lane, turn
}

func hasRel(rels []domain.Relation, from domain.Ref, edge string, to domain.Ref) bool {
	for _, r := range rels {
		if r.From == from && r.Edge == edge && r.To == to {
			return true
		}
	}
	return false
}

func TestAutoAssociateCreatedRecordsWithCallerPane(t *testing.T) {
	ctx := context.Background()
	st, disp, pane, lane, turn := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)

	// 1. Checklist via record.create gets paneId + auto paneId relation + lane/turn has_artifact.
	clRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "checklist",
		"title": "Talk Outline",
	})
	if err != nil {
		t.Fatalf("create checklist: %v", err)
	}
	cl := clRes.Done.(domain.Record)
	if got := cl.StringProp("paneId"); got != pane.ID {
		t.Fatalf("checklist paneId = %q, want %q", got, pane.ID)
	}
	rels, err := st.Related(ctx, cl.Ref(), "")
	if err != nil {
		t.Fatalf("related checklist: %v", err)
	}
	if !hasRel(rels, cl.Ref(), "paneId", pane.Ref()) {
		t.Fatalf("missing auto paneId relation on checklist: %+v", rels)
	}
	if !hasRel(rels, lane.Ref(), EdgeHasArtifact, cl.Ref()) {
		t.Fatalf("missing lane has_artifact relation on checklist: %+v", rels)
	}
	if !hasRel(rels, turn.Ref(), EdgeHasArtifact, cl.Ref()) {
		t.Fatalf("missing turn has_artifact relation on checklist: %+v", rels)
	}

	// 2. Child checklist_item (showInDotBar: never) is NOT stamped with paneId or has_artifact.
	itRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "checklist_item",
		"title": "Point 1",
		"props": map[string]any{"checklistId": cl.ID},
	})
	if err != nil {
		t.Fatalf("create checklist_item: %v", err)
	}
	item := itRes.Done.(domain.Record)
	if got := item.StringProp("paneId"); got != "" {
		t.Fatalf("checklist_item paneId = %q, want empty", got)
	}

	// 3. Custom user-defined noun automatically associates with caller pane too.
	customRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "design_note",
		"title": "Architecture Sketch",
	})
	if err != nil {
		t.Fatalf("create custom noun: %v", err)
	}
	custom := customRes.Done.(domain.Record)
	if got := custom.StringProp("paneId"); got != pane.ID {
		t.Fatalf("custom noun paneId = %q, want %q", got, pane.ID)
	}

	// 4. service.create and command.create automatically inherit caller pane.
	svcRes, err := disp.Execute(ctx, "service.create", map[string]any{
		"title": "Dev API",
		"port":  8080,
	})
	if err != nil {
		t.Fatalf("service.create: %v", err)
	}
	svc := svcRes.Done.(domain.Record)
	if got := svc.StringProp("paneId"); got != pane.ID {
		t.Fatalf("service paneId = %q, want %q", got, pane.ID)
	}
	svcRels, _ := st.Related(ctx, svc.Ref(), "")
	if !hasRel(svcRels, pane.Ref(), "runs_service", svc.Ref()) {
		t.Fatalf("missing runs_service relation for auto-linked service: %+v", svcRels)
	}

	cmdRes, err := disp.Execute(ctx, "command.create", map[string]any{
		"title":   "Run vet",
		"command": "go vet ./...",
	})
	if err != nil {
		t.Fatalf("command.create: %v", err)
	}
	cmd := cmdRes.Done.(domain.Record)
	if got := cmd.StringProp("paneId"); got != pane.ID {
		t.Fatalf("command paneId = %q, want %q", got, pane.ID)
	}

	// 5. Explicit paneId is preserved and not overwritten by $MABUCHII_PANE_ID.
	otherPane, err := st.Create(ctx, "pane", "pane-other", map[string]any{"title": "Other Pane"})
	if err != nil {
		t.Fatalf("create other pane: %v", err)
	}
	expRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "checklist",
		"title": "Explicit Pane Checklist",
		"props": map[string]any{"paneId": otherPane.ID},
	})
	if err != nil {
		t.Fatalf("create checklist with explicit paneId: %v", err)
	}
	if got := expRes.Done.(domain.Record).StringProp("paneId"); got != otherPane.ID {
		t.Fatalf("explicit paneId = %q, want %q", got, otherPane.ID)
	}

	// 6. Conflicting kinds (task, lane) are NOT auto-stamped with paneId.
	taskRes, err := disp.Execute(ctx, "task.create", map[string]any{"title": "Backlog Task"})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	if got := taskRes.Done.(domain.Record).StringProp("paneId"); got != "" {
		t.Fatalf("task paneId = %q, want empty", got)
	}

	// 7. Owner hand (TUI / Web UI) does NOT stamp $MABUCHII_PANE_ID.
	disp.SetOwner(func() bool { return true })
	ownerRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "checklist",
		"title": "Owner Checklist",
	})
	if err != nil {
		t.Fatalf("owner create checklist: %v", err)
	}
	if got := ownerRes.Done.(domain.Record).StringProp("paneId"); got != "" {
		t.Fatalf("owner checklist paneId = %q, want empty", got)
	}
	disp.SetOwner(nil)
	webRes, err := disp.Execute(domain.WithOrigin(ctx, domain.OriginWebPage), "record.create", map[string]any{
		"kind":  "checklist",
		"title": "Web Checklist",
	})
	if err != nil {
		t.Fatalf("web create checklist: %v", err)
	}
	if got := webRes.Done.(domain.Record).StringProp("paneId"); got != "" {
		t.Fatalf("web checklist paneId = %q, want empty", got)
	}

	// 8. Non-existent $MABUCHII_PANE_ID stays hermetic (ignored).
	t.Setenv("MABUCHII_PANE_ID", "pane-does-not-exist")
	hermeticRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "checklist",
		"title": "Hermetic Checklist",
	})
	if err != nil {
		t.Fatalf("hermetic create checklist: %v", err)
	}
	if got := hermeticRes.Done.(domain.Record).StringProp("paneId"); got != "" {
		t.Fatalf("hermetic checklist paneId = %q, want empty", got)
	}
}

func TestQuestionsBelongToTheCallerPane(t *testing.T) {
	ctx := t.Context()
	st, disp, pane, _, _ := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)
	proj, err := st.Create(ctx, "project", "proj-caller", map[string]any{"title": "Caller Project"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, pane.Ref(), EdgeInProject, proj.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"question.ask", "decision.ask"} {
		res, err := disp.Execute(ctx, action, map[string]any{"title": "Which one?", "choices": []any{"a", "b"}})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		rec := res.Done.(domain.Record)
		rels, err := st.Related(ctx, rec.Ref(), "")
		if err != nil {
			t.Fatal(err)
		}
		if !hasRel(rels, pane.Ref(), "captured", rec.Ref()) {
			t.Errorf("%s: the pane has not captured it: %+v", action, rels)
		}
		if !hasRel(rels, rec.Ref(), EdgeInProject, proj.Ref()) {
			t.Errorf("%s: it is not in the project of the pane: %+v", action, rels)
		}
	}
}

func TestOnlyArtifactsAreLinkedToTheCallerPane(t *testing.T) {
	ctx := t.Context()
	st, disp, pane, lane, _ := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)
	// With a pane that is named, these keep it, and are still no artifacts of its lane.
	for _, kind := range []string{"message", "schedule", "checklist_item", "step_signal", "draft", "run", "topic"} {
		res, err := disp.Execute(ctx, "record.create", map[string]any{"kind": kind, "title": "Not an artifact", "props": map[string]any{"paneId": pane.ID}})
		if err != nil {
			t.Fatalf("create %s: %v", kind, err)
		}
		rec := res.Done.(domain.Record)
		rels, err := st.Related(ctx, rec.Ref(), "")
		if err != nil {
			t.Fatal(err)
		}
		if hasRel(rels, lane.Ref(), EdgeHasArtifact, rec.Ref()) {
			t.Errorf("a %s is an artifact of the lane", kind)
		}
	}
	// Mabuchii's own bookkeeping belongs to no pane, also when it runs an action.
	own := store.Automatic(ctx)
	res, err := disp.Execute(own, "record.create", map[string]any{"kind": "slack_message", "title": "From outside"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Done.(domain.Record).StringProp("paneId"); got != "" {
		t.Errorf("a synced record has the pane %q", got)
	}
}

func TestARunInTheBackgroundLeavesThePane(t *testing.T) {
	st, _, pane, _, _ := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)
	eng := pipeline.NewEngine(st, nil, nil)
	disp := New(st, catalog.NewDefault(), nil, eng)
	defer eng.Stop(10 * time.Second)
	if _, err := st.Upsert(t.Context(), "pipeline", "p", map[string]any{"title": "p", "useWorktree": false, "steps": []any{map[string]any{
		"id": "make", "name": "make", "kind": "record", "action": "record.create", "args": map[string]any{"kind": "document", "title": "Made later"},
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(t.Context(), "pipeline.run", map[string]any{"id": "p", "wait": false}); err != nil {
		t.Fatal(err)
	}
	var made []domain.Record
	for end := time.Now().Add(20 * time.Second); len(made) == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		made, _ = st.List(t.Context(), domain.Query{Kind: "document", Filters: map[string]string{"title": "Made later"}})
	}
	if len(made) != 1 || made[0].StringProp("paneId") != "" {
		t.Errorf("the run should make one document without a pane: %+v", made)
	}
}

func TestTheProjectOfTheCallerPaneGoesBeforeTheActiveOne(t *testing.T) {
	ctx := t.Context()
	st, disp, pane, _, _ := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)
	t.Setenv("MABUCHII_PROJECT_ID", "")
	for _, id := range []string{"proj-caller", "proj-active"} {
		if _, err := st.Create(ctx, "project", id, map[string]any{"title": id}); err != nil {
			t.Fatal(err)
		}
	}
	caller, active := domain.Ref{Kind: "project", ID: "proj-caller"}, domain.Ref{Kind: "project", ID: "proj-active"}
	if _, err := st.Relate(ctx, pane.Ref(), EdgeInProject, caller, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(ctx, "setting", "project.active", map[string]any{"value": active.ID}); err != nil {
		t.Fatal(err)
	}
	created := func(action string, args map[string]any, in, notIn domain.Ref) domain.Record {
		t.Helper()
		res, err := disp.Execute(ctx, action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		rec := res.Done.(domain.Record)
		rels, err := st.Related(ctx, rec.Ref(), EdgeInProject)
		if err != nil {
			t.Fatal(err)
		}
		if !hasRel(rels, rec.Ref(), EdgeInProject, in) || hasRel(rels, rec.Ref(), EdgeInProject, notIn) {
			t.Errorf("%s: want only %s: %+v", action, in, rels)
		}
		return rec
	}
	created("task.create", map[string]any{"title": "T"}, caller, active)
	created("schedule.create", map[string]any{"title": "S"}, caller, active)
	created("record.create", map[string]any{"kind": "topic", "title": "R"}, caller, active)
	if lane := created("lane.create", map[string]any{"title": "L"}, caller, active); lane.StringProp("orchestratorPaneId") != pane.ID {
		t.Errorf("the lane of an agent has the orchestrator %q", lane.StringProp("orchestratorPaneId"))
	}
	disp.SetOwner(func() bool { return true })
	if lane := created("lane.create", map[string]any{"title": "Of the owner"}, active, caller); lane.StringProp("orchestratorPaneId") != "" {
		t.Errorf("the lane of the owner has the orchestrator %q", lane.StringProp("orchestratorPaneId"))
	}
}

func TestAnUpdateDoesNotTakeARecordIntoTheCallerPane(t *testing.T) {
	ctx := t.Context()
	st, disp, pane, _, _ := newCallerPaneTestEnv(t)
	t.Setenv("MABUCHII_PANE_ID", pane.ID)
	proj, err := st.Create(ctx, "project", "proj-caller", map[string]any{"title": "Caller Project"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, pane.Ref(), EdgeInProject, proj.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	other, err := st.Create(ctx, "pane", "pane-alone", map[string]any{"title": "In no project", "cwd": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "agent.event", map[string]any{"pane": other.ID, "state": "working"}); err != nil {
		t.Fatal(err)
	}
	if rels, err := st.Related(ctx, other.Ref(), EdgeInProject); err != nil || len(rels) > 0 {
		t.Errorf("the pane came into a project: %+v %v", rels, err)
	}
	if got, err := st.Get(ctx, proj.Ref()); err != nil || len(domain.Strings(got.Props["dirs"])) > 0 {
		t.Errorf("the project got folders: %+v %v", got.Props, err)
	}
}
