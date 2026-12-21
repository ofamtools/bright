package dispatch

import (
	"context"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func TestUniversalTaggingAndQueueUnloading(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, nil, nil)
	disp := New(st, cat, nil, pipe)

	// Create 2 tasks with different priorities and tag both with `#queue:quick` + a brand new `#custom:qa` tag.
	tLow, err := st.Create(ctx, "task", "task-low", map[string]any{"title": "Low priority task", "status": "todo", "priority": "p2", "order": 20})
	if err != nil {
		t.Fatalf("create tLow: %v", err)
	}
	tHigh, err := st.Create(ctx, "task", "task-high", map[string]any{"title": "High priority task", "status": "todo", "priority": "p0", "order": 10})
	if err != nil {
		t.Fatalf("create tHigh: %v", err)
	}

	// tag.add auto-creates new tag records and syncs both `tags` prop and `tagged` relations!
	if _, err := disp.Execute(ctx, "tag.add", map[string]any{"kind": "task", "id": tLow.ID, "tag": "queue:quick"}); err != nil {
		t.Fatalf("tag.add tLow: %v", err)
	}
	if _, err := disp.Execute(ctx, "tag.add", map[string]any{"kind": "task", "id": tHigh.ID, "tag": "#queue:quick"}); err != nil {
		t.Fatalf("tag.add tHigh: %v", err)
	}
	if _, err := disp.Execute(ctx, "tag.add", map[string]any{"kind": "task", "id": tHigh.ID, "tag": "custom:qa"}); err != nil {
		t.Fatalf("tag.add custom: %v", err)
	}

	// Verify custom tag record was auto-created and relation edge exists.
	reloadedHigh, _ := st.Get(ctx, tHigh.Ref())
	if !reloadedHigh.HasTag("queue:quick") || !reloadedHigh.HasTag("custom:qa") {
		t.Fatalf("expected both tags on tHigh, got %v", reloadedHigh.Tags())
	}
	rels, _ := st.Related(ctx, tHigh.Ref(), "tagged")
	taggedEdges := 0
	for _, r := range rels {
		if r.Edge == "tagged" {
			taggedEdges++
		}
	}
	if taggedEdges != 2 {
		t.Fatalf("expected 2 tagged relation edges, got %d", taggedEdges)
	}

	// Verify Store.List Query{Tag: "queue:quick"} returns both tasks.
	taggedList, err := st.List(ctx, domain.Query{Kind: "task", Tag: "queue:quick"})
	if err != nil || len(taggedList) != 2 {
		t.Fatalf("expected 2 tasks tagged queue:quick, got len=%d err=%v", len(taggedList), err)
	}

	// Unload next 1 item from `#queue:quick` using tag's defaultPipelineId (`pipe-delegate`) + removeTagAfter=true!
	// Priority p0 (tHigh) MUST unload before p2 (tLow)!
	res, err := disp.Execute(ctx, "tag.run_action", map[string]any{
		"tag":            "queue:quick",
		"limit":          1,
		"removeTagAfter": true,
	})
	if err != nil {
		t.Fatalf("tag.run_action: %v", err)
	}
	if res.Message == "" {
		t.Fatalf("expected non-empty summary message")
	}

	// tHigh should now be in_progress (from pipe-delegate) and NO LONGER tagged queue:quick; tLow stays queued!
	afterHigh, _ := st.Get(ctx, tHigh.Ref())
	afterLow, _ := st.Get(ctx, tLow.Ref())
	if afterHigh.StringProp("status") != "in_progress" {
		t.Fatalf("expected p0 task unloaded into pipe-delegate (in_progress), got %q", afterHigh.StringProp("status"))
	}
	if afterHigh.HasTag("queue:quick") {
		t.Fatalf("expected removeTagAfter=true to remove queue:quick from tHigh, tags=%v", afterHigh.Tags())
	}
	if !afterLow.HasTag("queue:quick") || afterLow.StringProp("status") != "todo" {
		t.Fatalf("expected p2 task still queued in queue:quick, status=%q tags=%v", afterLow.StringProp("status"), afterLow.Tags())
	}
}
