package domain

import (
	"testing"
	"time"
)

func makeSlotPane(id, runID, pipeID, status string, createdAt time.Time) Record {
	props := map[string]any{
		"title":     id,
		"runStatus": status,
	}
	if runID != "" {
		props["runId"] = runID
	}
	if pipeID != "" {
		props["pipelineId"] = pipeID
	}
	return Record{
		Kind:      "pane",
		ID:        id,
		Props:     props,
		CreatedAt: createdAt,
	}
}

func TestPipelineSlotGroupingCollapsesSameRunIntoSingleSlot(t *testing.T) {
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	panes := []Record{
		makeSlotPane("pane-solo-1", "", "", "running", base),
		makeSlotPane("pane-r1-s2", "run-1", "pipe-tdd", "running", base.Add(2*time.Minute)),
		makeSlotPane("pane-solo-2", "", "", "idle", base.Add(3*time.Minute)),
		makeSlotPane("pane-r1-s1", "run-1", "pipe-tdd", "exited", base.Add(1*time.Minute)),
		makeSlotPane("pane-r2-s1", "run-2", "pipe-del", "exited", base.Add(4*time.Minute)),
		makeSlotPane("pane-r1-s3", "run-1", "pipe-tdd", "idle", base.Add(5*time.Minute)),
		makeSlotPane("pane-r2-s2", "run-2", "pipe-del", "needs_input", base.Add(6*time.Minute)),
	}

	slots := GroupPipelinePaneSlots(panes, nil)
	if len(slots) != 4 {
		t.Fatalf("expected 4 slots (2 standalone + 2 pipeline runs), got %d", len(slots))
	}

	// Slot 0: standalone pane-solo-1
	if slots[0].IsPipeline || slots[0].Primary().ID != "pane-solo-1" || slots[0].StageLabel() != "" {
		t.Fatalf("slot 0 unexpected: %+v", slots[0])
	}
	// Slot 1: run-1 with 3 panes ordered chronologically s1, s2, s3; active prefers running s2!
	if !slots[1].IsPipeline || slots[1].RunID != "run-1" || slots[1].PipelineID != "pipe-tdd" {
		t.Fatalf("slot 1 metadata mismatch: %+v", slots[1])
	}
	if slots[1].StageCount() != 3 {
		t.Fatalf("slot 1 expected 3 stages, got %d", slots[1].StageCount())
	}
	if slots[1].Panes[0].ID != "pane-r1-s1" || slots[1].Panes[1].ID != "pane-r1-s2" || slots[1].Panes[2].ID != "pane-r1-s3" {
		t.Fatalf("slot 1 stages not chronologically ordered: %+v", slots[1].Panes)
	}
	if slots[1].Primary().ID != "pane-r1-s2" || slots[1].StageLabel() != "2/3" {
		t.Fatalf("slot 1 expected active running stage s2 (2/3), got %s (%s)", slots[1].Primary().ID, slots[1].StageLabel())
	}
	// Slot 2: standalone pane-solo-2
	if slots[2].IsPipeline || slots[2].Primary().ID != "pane-solo-2" {
		t.Fatalf("slot 2 unexpected: %+v", slots[2])
	}
	// Slot 3: run-2 with 2 panes, active is needs_input s2 (2/2)
	if !slots[3].IsPipeline || slots[3].Primary().ID != "pane-r2-s2" || slots[3].StageLabel() != "2/2" {
		t.Fatalf("slot 3 unexpected: %+v", slots[3])
	}
}

func TestPipelineSlotDefaultActiveFallsBackToNewestWhenNoneRunning(t *testing.T) {
	base := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
	panes := []Record{
		makeSlotPane("p-1", "run-done", "pipe-a", "exited", base),
		makeSlotPane("p-2", "run-done", "pipe-a", "exited", base.Add(time.Minute)),
		makeSlotPane("p-3", "run-done", "pipe-a", "idle", base.Add(2*time.Minute)),
	}
	slots := GroupPipelinePaneSlots(panes, nil)
	if len(slots) != 1 {
		t.Fatalf("expected 1 slot, got %d", len(slots))
	}
	if slots[0].Primary().ID != "p-3" || slots[0].ActiveStageNumber() != 3 {
		t.Fatalf("expected newest stage p-3, got %s (stage %d)", slots[0].Primary().ID, slots[0].ActiveStageNumber())
	}
}

func TestPipelineSlotPinnedStageOverrideAndCycle(t *testing.T) {
	base := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	panes := []Record{
		makeSlotPane("p-1", "run-x", "pipe-x", "exited", base),
		makeSlotPane("p-2", "run-x", "pipe-x", "running", base.Add(time.Minute)),
		makeSlotPane("p-3", "run-x", "pipe-x", "idle", base.Add(2*time.Minute)),
	}
	slots := GroupPipelinePaneSlots(panes, map[string]string{"run-x": "p-1"})
	if slots[0].Primary().ID != "p-1" || slots[0].StageLabel() != "1/3" {
		t.Fatalf("expected pinned stage p-1 (1/3), got %s (%s)", slots[0].Primary().ID, slots[0].StageLabel())
	}

	next, id, changed := CyclePipelineSlotStage(slots, 0, 1)
	if !changed || id != "p-2" || next.StageLabel() != "2/3" {
		t.Fatalf("cycle +1 failed: changed=%v id=%s label=%s", changed, id, next.StageLabel())
	}
	// Wrap backward from index 0 -> last stage p-3
	prev, id, changed := CyclePipelineSlotStage(slots, 0, -1)
	if !changed || id != "p-3" || prev.StageLabel() != "3/3" {
		t.Fatalf("cycle -1 wrap failed: changed=%v id=%s label=%s", changed, id, prev.StageLabel())
	}
	// Single-pane slot cycle is a no-op
	solo := GroupPipelinePaneSlots([]Record{makeSlotPane("solo", "", "", "running", base)}, nil)
	_, id, changed = CyclePipelineSlotStage(solo, 0, 1)
	if changed || id != "solo" {
		t.Fatalf("single-pane cycle should not change: changed=%v id=%s", changed, id)
	}
}

func TestPipelineSlotFindAndSelectPane(t *testing.T) {
	base := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	slots := GroupPipelinePaneSlots([]Record{
		makeSlotPane("solo", "", "", "running", base),
		makeSlotPane("st-1", "run-z", "pipe-z", "exited", base.Add(time.Minute)),
		makeSlotPane("st-2", "run-z", "pipe-z", "running", base.Add(2*time.Minute)),
	}, nil)

	si, pi, ok := FindPipelineSlotByPane(slots, "st-1")
	if !ok || si != 1 || pi != 0 {
		t.Fatalf("FindPipelineSlotByPane(st-1) = (%d,%d,%v), want (1,0,true)", si, pi, ok)
	}
	if !slots[1].ContainsPane("st-1") || slots[1].ContainsPane("missing") {
		t.Fatalf("ContainsPane mismatch")
	}
	sel, found := slots[1].SelectPane("st-1")
	if !found || sel.Primary().ID != "st-1" {
		t.Fatalf("SelectPane(st-1) failed: %+v", sel)
	}
	if _, _, ok := FindPipelineSlotByPane(slots, "nope"); ok {
		t.Fatalf("expected missing pane not found")
	}
	if empty := GroupPipelinePaneSlots(nil, nil); len(empty) != 0 {
		t.Fatalf("expected empty slice for nil input, got %d", len(empty))
	}
}
