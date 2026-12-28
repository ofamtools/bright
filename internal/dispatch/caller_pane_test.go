package dispatch

import (
	"context"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/store"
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
	t.Setenv("BRIGHT_PANE_ID", pane.ID)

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

	// 5. Explicit paneId is preserved and not overwritten by $BRIGHT_PANE_ID.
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

	// 7. Owner hand (TUI / Web UI) does NOT stamp $BRIGHT_PANE_ID.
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

	// 8. Non-existent $BRIGHT_PANE_ID stays hermetic (ignored).
	t.Setenv("BRIGHT_PANE_ID", "pane-does-not-exist")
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
