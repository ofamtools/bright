package workqueue

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/sysstats"
)

type fakeMux struct {
	mux.Backend
	panes []mux.PaneInfo
}

func (f *fakeMux) List() []mux.PaneInfo { return append([]mux.PaneInfo(nil), f.panes...) }

func openWorkQueueTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	return st
}

func healthyStats() sysstats.Snapshot {
	return sysstats.Snapshot{
		HasCPU:         true,
		SysCPUPct:      22,
		CPUCores:       8,
		HasRAM:         true,
		SysRAMPct:      45,
		HasDisk:        true,
		DiskFreeBytes:  120 << 30,
		DiskTotalBytes: 500 << 30,
	}
}

func TestParseIOHIDIdleNanos(t *testing.T) {
	raw := []byte(`
  | |   "HIDIdleTime" = 1860000000000
  | |   "IOClass" = "IOHIDSystem"
`)
	d, ok := parseIOHIDIdleNanos(raw)
	if !ok || d != 31*time.Minute {
		t.Fatalf("parseIOHIDIdleNanos = (%v, %v), want (31m, true)", d, ok)
	}
}

func TestIdleWorkQueueWaitsFor30mThenPollsEveryMinuteAndPlansWithSubitems(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)
	m := &fakeMux{}

	cl, err := st.Create(ctx, "checklist", "cl-idle", map[string]any{
		"title":  "Backend Cleanup",
		"states": []string{"open", "done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := st.Create(ctx, "checklist_item", "ci-idle-root", map[string]any{
		"title":       "Refactor caching layer",
		"checklistId": cl.ID,
		"state":       "open",
		"tags":        []string{"queue:idle"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist_item", "ci-idle-sub", map[string]any{
		"title":       "Add cache invalidation metrics",
		"checklistId": cl.ID,
		"state":       "open",
		"parentId":    parent.ID,
		"tags":        []string{"idle"}, // child also tagged: must NOT double-dispatch!
	}); err != nil {
		t.Fatal(err)
	}
	// Legacy task tagged #idle must NOT be pulled under default checklist-only sourceKinds.
	if _, err := st.Create(ctx, "task", "t-legacy-ignored", map[string]any{
		"title":  "Legacy task should not be pulled",
		"status": "todo",
		"tags":   []string{"idle"},
	}); err != nil {
		t.Fatal(err)
	}

	var spawned []map[string]any
	r := NewRunner(st, m, func(_ context.Context, args map[string]any) (domain.Record, error) {
		spawned = append(spawned, args)
		id := "pane-idle-1"
		m.panes = append(m.panes, mux.PaneInfo{ID: id, Harness: "claude", Status: "running", Alive: true})
		return domain.Record{Kind: "pane", ID: id}, nil
	})
	r.SetStatsFunc(healthyStats)

	t0 := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)

	// 1. Only 10 min idle (< 30m threshold): must NOT pull.
	r.SetIdleFunc(func(context.Context) (time.Duration, bool) { return 10 * time.Minute, true })
	sum, err := r.TickWorkQueues(ctx, t0, "queue-idle", false)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Pulled != 0 || len(spawned) != 0 {
		t.Fatalf("expected 0 pulled while only 10m idle, got %+v", sum)
	}

	// 2. 31 min idle (>= 30m) and 1 min later: pulls parent checklist_item with sub-item and planning-first protocol.
	r.SetIdleFunc(func(context.Context) (time.Duration, bool) { return 31 * time.Minute, true })
	sum, err = r.TickWorkQueues(ctx, t0.Add(time.Minute), "queue-idle", false)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Pulled != 1 || len(spawned) != 1 {
		t.Fatalf("expected 1 item pulled when 31m idle, got pulled=%d spawned=%d outcomes=%+v", sum.Pulled, len(spawned), sum.Outcomes)
	}
	prompt := domain.FormatValue(spawned[0]["prompt"])
	if !strings.Contains(prompt, "Refactor caching layer") || !strings.Contains(prompt, "Add cache invalidation metrics") {
		t.Fatalf("prompt missing parent or sub-item:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Planning Session First") || !strings.Contains(prompt, "mabu checklist_item pick_state --id <id> --state done") {
		t.Fatalf("prompt missing planning-first or checklist_item completion command:\n%s", prompt)
	}
	if strings.Contains(prompt, "mabu task complete") {
		t.Fatalf("checklist_item prompt must not reference mabu task complete:\n%s", prompt)
	}

	// 3. Next 1-minute tick: child and legacy task must NOT be dispatched.
	sum, err = r.TickWorkQueues(ctx, t0.Add(2*time.Minute), "queue-idle", false)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Pulled != 0 || len(spawned) != 1 {
		t.Fatalf("expected no duplicate child or legacy task pull, got pulled=%d spawned=%d", sum.Pulled, len(spawned))
	}

	// 4. Mark both checklist_items done -> next tick reconciles queue_entry to done.
	_, _ = st.SetProperty(ctx, parent.Ref(), "state", "done")
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "checklist_item", ID: "ci-idle-sub"}, "state", "done")
	if _, err := r.TickWorkQueues(ctx, t0.Add(3*time.Minute), "queue-idle", false); err != nil {
		t.Fatal(err)
	}
	entries, _ := st.List(ctx, domain.Query{Kind: "queue_entry", Filters: map[string]string{"queueId": "queue-idle"}})
	if len(entries) != 1 || entries[0].StringProp("state") != domain.EntryDone {
		t.Fatalf("expected reconciled done entry, got %+v", entries)
	}
}

func TestReadyQueueHonorsSlotsSystemResourcesAndChecklists(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)
	m := &fakeMux{}

	cl, err := st.Create(ctx, "checklist", "cl-ready", map[string]any{
		"title":  "Ready Checklist",
		"states": []string{"open", "done"},
		"tags":   []string{"ready"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist_item", "ci-cl-item", map[string]any{
		"title":       "Ship ready checklist item",
		"checklistId": cl.ID,
		"state":       "open",
	}); err != nil {
		t.Fatal(err)
	}

	var spawned []map[string]any
	r := NewRunner(st, m, func(_ context.Context, args map[string]any) (domain.Record, error) {
		spawned = append(spawned, args)
		return domain.Record{Kind: "pane", ID: "pane-ready-1"}, nil
	})
	t0 := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)

	// 1. Overloaded CPU blocks pull.
	hot := healthyStats()
	hot.SysCPUPct = 94
	r.SetStatsFunc(func() sysstats.Snapshot { return hot })
	sum, err := r.TickWorkQueues(ctx, t0, "queue-ready", false)
	if err != nil || sum.Pulled != 0 {
		t.Fatalf("expected 0 pulled under high CPU, got sum=%+v err=%v", sum, err)
	}

	// 2. Full active agent slots blocks pull (default max 3).
	r.SetStatsFunc(healthyStats)
	m.panes = []mux.PaneInfo{
		{ID: "p1", Harness: "claude", Status: "running", Alive: true},
		{ID: "p2", Harness: "codex", Status: "working", Alive: true},
		{ID: "p3", Harness: "antigravity", Status: "running", Alive: true},
	}
	sum, err = r.TickWorkQueues(ctx, t0.Add(time.Minute), "queue-ready", false)
	if err != nil || sum.Pulled != 0 {
		t.Fatalf("expected 0 pulled when 3/3 slots active, got sum=%+v err=%v", sum, err)
	}

	// 3. One slot opens -> pulls tagged checklist with all open items.
	m.panes[2].Status = "idle"
	sum, err = r.TickWorkQueues(ctx, t0.Add(2*time.Minute), "queue-ready", false)
	if err != nil || sum.Pulled != 1 || len(spawned) != 1 {
		t.Fatalf("expected 1 checklist pulled with open slot, got sum=%+v err=%v", sum, err)
	}
	if !strings.Contains(domain.FormatValue(spawned[0]["prompt"]), "Ship ready checklist item") {
		t.Fatalf("expected checklist open items included in prompt:\n%s", spawned[0]["prompt"])
	}
}

func TestReleaseQueueStallWatchdogSpawnsDrainAgentWhenUnchanged(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)
	m := &fakeMux{}

	q, err := st.Create(ctx, "queue", "q-rel", map[string]any{
		"title":            "Release Mabuchii",
		"queueKind":        "pipeline",
		"runPipelineId":    "release-what-is-ready",
		"autoDrainStalled": true,
		"stallCheckSec":    300,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "queue_entry", "ent-stuck", map[string]any{
		"title":   "Stuck branch",
		"queueId": q.ID,
		"state":   domain.EntryWaitsForYou,
		"branch":  "fix/stuck-branch",
		"commit":  "abc12345",
		"reason":  "merge conflict on main",
	}); err != nil {
		t.Fatal(err)
	}

	var spawned []map[string]any
	r := NewRunner(st, m, func(_ context.Context, args map[string]any) (domain.Record, error) {
		spawned = append(spawned, args)
		id := "pane-drain-1"
		m.panes = append(m.panes, mux.PaneInfo{ID: id, Harness: "claude", Status: "running", Alive: true})
		return domain.Record{Kind: "pane", ID: id}, nil
	})
	r.SetStatsFunc(healthyStats)
	t0 := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)

	// 1. First check snapshots waiting items without spawning.
	sum, err := r.CheckStalledQueues(ctx, t0, q.ID, false)
	if err != nil || sum.Spawned != 0 {
		t.Fatalf("first check should snapshot without spawning, got %+v err=%v", sum, err)
	}

	// 2. Second check 5m later with exact same items -> spawns drain agent.
	sum, err = r.CheckStalledQueues(ctx, t0.Add(5*time.Minute), q.ID, false)
	if err != nil || sum.Spawned != 1 || len(spawned) != 1 {
		t.Fatalf("second check with unchanged items should spawn drain agent, got %+v err=%v", sum, err)
	}
	if !strings.Contains(domain.FormatValue(spawned[0]["prompt"]), "fix/stuck-branch") {
		t.Fatalf("drain prompt missing stalled branch:\n%s", spawned[0]["prompt"])
	}

	// 3. Third check 10m later while drain agent is still alive -> does NOT double-spawn.
	sum, err = r.CheckStalledQueues(ctx, t0.Add(10*time.Minute), q.ID, false)
	if err != nil || sum.Spawned != 0 || len(spawned) != 1 {
		t.Fatalf("should not double-spawn while drain agent is alive, got %+v err=%v", sum, err)
	}
}

func TestReleaseQueueAutoClosesMergedAndWatchesOrphanedGivenBackEntries(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)
	m := &fakeMux{
		panes: []mux.PaneInfo{
			{ID: "pane-live-repair", Harness: "claude", Status: "running", Alive: true},
		},
	}

	repo, err := st.Create(ctx, "repo", "repo-rel", map[string]any{
		"title": "mabuchii",
		"path":  "/tmp/fake-repo",
	})
	if err != nil {
		t.Fatal(err)
	}
	q, err := st.Create(ctx, "queue", "q-rel-auto", map[string]any{
		"title":            "Release Mabuchii",
		"queueKind":        "pipeline",
		"runPipelineId":    "release-what-is-ready",
		"repoId":           repo.ID,
		"autoDrainStalled": true,
		"stallCheckSec":    300,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Already-merged given_back entry -> should be auto-closed immediately.
	if _, err := st.Create(ctx, "queue_entry", "ent-merged", map[string]any{
		"title":   "Already merged feature",
		"queueId": q.ID,
		"state":   domain.EntryGivenBack,
		"branch":  "feat/already-merged",
		"commit":  "11111111",
		"reason":  "handled manually",
	}); err != nil {
		t.Fatal(err)
	}
	// 2. Unmerged given_back entry with a live repair agent -> should NOT trigger stall drain.
	if _, err := st.Create(ctx, "queue_entry", "ent-active-repair", map[string]any{
		"title":        "Being repaired",
		"queueId":      q.ID,
		"state":        domain.EntryGivenBack,
		"branch":       "feat/active-repair",
		"commit":       "22222222",
		"repairPaneId": "pane-live-repair",
	}); err != nil {
		t.Fatal(err)
	}
	// 3. Unmerged given_back entry whose agent is gone -> should be watched & drained.
	if _, err := st.Create(ctx, "queue_entry", "ent-orphaned", map[string]any{
		"title":   "Orphaned clash",
		"queueId": q.ID,
		"state":   domain.EntryGivenBack,
		"branch":  "fix/orphaned-clash",
		"commit":  "33333333",
		"paneId":  "pane-dead",
		"reason":  "rebase conflict on main",
	}); err != nil {
		t.Fatal(err)
	}

	var spawned []map[string]any
	r := NewRunner(st, m, func(_ context.Context, args map[string]any) (domain.Record, error) {
		spawned = append(spawned, args)
		id := "pane-drain-orphan"
		m.panes = append(m.panes, mux.PaneInfo{ID: id, Harness: "claude", Status: "running", Alive: true})
		return domain.Record{Kind: "pane", ID: id}, nil
	})
	r.SetStatsFunc(healthyStats)
	r.SetMergedFunc(func(_ context.Context, _, branch, _ string) bool {
		return branch == "feat/already-merged"
	})

	t0 := time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC)

	// First check: closes ent-merged and snapshots ent-orphaned (ignoring ent-active-repair).
	if _, err := r.CheckStalledQueues(ctx, t0, q.ID, false); err != nil {
		t.Fatal(err)
	}
	mergedRec, err := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: "ent-merged"})
	if err != nil {
		t.Fatal(err)
	}
	if mergedRec.StringProp("state") != domain.EntryClosed {
		t.Fatalf("ent-merged state = %q, want %q", mergedRec.StringProp("state"), domain.EntryClosed)
	}
	if len(spawned) != 0 {
		t.Fatalf("first check should snapshot without spawning, got %d spawned", len(spawned))
	}

	// Second check 5m later: spawns drain agent ONLY for ent-orphaned.
	sum, err := r.CheckStalledQueues(ctx, t0.Add(5*time.Minute), q.ID, false)
	if err != nil || sum.Spawned != 1 || len(spawned) != 1 {
		t.Fatalf("expected 1 drain agent for orphaned entry, got sum=%+v err=%v", sum, err)
	}
	prompt := domain.FormatValue(spawned[0]["prompt"])
	if !strings.Contains(prompt, "fix/orphaned-clash") {
		t.Fatalf("drain prompt missing orphaned branch:\n%s", prompt)
	}
	if strings.Contains(prompt, "feat/active-repair") || strings.Contains(prompt, "feat/already-merged") {
		t.Fatalf("drain prompt unexpectedly included active-repair or merged entry:\n%s", prompt)
	}
}

func TestWorkQueueSkipsMigratedChecklistItemsAndSupportsTaskBackedChecklists(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)
	m := &fakeMux{}

	cl, err := st.Create(ctx, "checklist", "cl-focus", map[string]any{
		"title":  "To Focus On",
		"states": []string{"open", "done"},
		"tags":   []string{"ready"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Unified checklist item stored as task with checklistId.
	if _, err := st.Create(ctx, "task", "task-focus-1", map[string]any{
		"title":       "Ship unified checklist queue",
		"checklistId": cl.ID,
		"status":      "open",
	}); err != nil {
		t.Fatal(err)
	}
	// Legacy migrated checklist_item must be ignored.
	clOther, err := st.Create(ctx, "checklist", "cl-other", map[string]any{
		"title":  "Other List",
		"states": []string{"open", "done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist_item", "ci-migrated", map[string]any{
		"title":            "Stale migrated item",
		"checklistId":      clOther.ID,
		"state":            "open",
		"tags":             []string{"ready"},
		"migratedToTaskId": "task-other-done",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "task", "task-other-done", map[string]any{
		"title":       "Already completed migrated task",
		"checklistId": clOther.ID,
		"status":      "done",
		"tags":        []string{"ready"},
	}); err != nil {
		t.Fatal(err)
	}
	// Open item tagged #ready inside a custom checklist (unified task backing).
	if _, err := st.Create(ctx, "task", "task-in-custom-cl", map[string]any{
		"title":       "Single ready item in custom checklist",
		"checklistId": clOther.ID,
		"status":      "open",
		"tags":        []string{"ready"},
	}); err != nil {
		t.Fatal(err)
	}
	// Standalone default-list task tagged #ready must NOT be pulled.
	if _, err := st.Create(ctx, "task", "task-standalone-ignored", map[string]any{
		"title":  "Standalone task ignored",
		"status": "todo",
		"tags":   []string{"ready"},
	}); err != nil {
		t.Fatal(err)
	}

	var spawned []map[string]any
	r := NewRunner(st, m, func(_ context.Context, args map[string]any) (domain.Record, error) {
		spawned = append(spawned, args)
		return domain.Record{Kind: "pane", ID: "pane-focus-" + domain.FormatValue(len(spawned))}, nil
	})
	r.SetStatsFunc(healthyStats)
	t0 := time.Date(2027, 1, 1, 4, 30, 0, 0, time.UTC)

	// Pull 1: tagged checklist cl-focus with task-backed items -> prompt uses mabu task complete.
	sum, err := r.TickWorkQueues(ctx, t0, "queue-ready", false)
	if err != nil || sum.Pulled != 1 || len(spawned) != 1 {
		t.Fatalf("expected 1 pulled checklist, got sum=%+v err=%v", sum, err)
	}
	if sum.Outcomes[0].Pulled[0] != "checklist:cl-focus" {
		t.Fatalf("pulled = %v, want [checklist:cl-focus]", sum.Outcomes[0].Pulled)
	}
	prompt := domain.FormatValue(spawned[0]["prompt"])
	if !strings.Contains(prompt, "Ship unified checklist queue") || !strings.Contains(prompt, "mabu task complete --id <id>") {
		t.Fatalf("task-backed checklist prompt missing item or task complete command:\n%s", prompt)
	}

	// Pull 2: pulls single ready item inside custom checklist cl-other; skips migrated item & standalone task.
	sum, err = r.TickWorkQueues(ctx, t0.Add(time.Minute), "queue-ready", false)
	if err != nil || sum.Pulled != 1 || len(spawned) != 2 {
		t.Fatalf("expected 1 custom-checklist item pulled, got sum=%+v err=%v", sum, err)
	}
	if sum.Outcomes[0].Pulled[0] != "task:task-in-custom-cl" {
		t.Fatalf("pulled = %v, want [task:task-in-custom-cl]", sum.Outcomes[0].Pulled)
	}

	// Pull 3: nothing else eligible (migrated ci-migrated and standalone task-standalone-ignored skipped).
	sum, err = r.TickWorkQueues(ctx, t0.Add(2*time.Minute), "queue-ready", false)
	if err != nil || sum.Pulled != 0 {
		t.Fatalf("expected 0 remaining eligible items, got sum=%+v err=%v", sum, err)
	}
}

func TestWorkQueueAndStallPromptsUseOptionalCustomizableOnDone(t *testing.T) {
	ctx := context.Background()
	st := openWorkQueueTestStore(t)

	qTag, err := st.Create(ctx, "queue", "q-tag-custom", map[string]any{
		"title":         "Tag Queue",
		"queueKind":     "tag_work",
		"planningFirst": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.Create(ctx, "task", "tk-wq-plain", map[string]any{"title": "Plain item", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. No queue words and no release queue -> no hardcoded mabu queue add.
	spec := BuildWorkPrompt(ctx, st, qTag, tk)
	if strings.Contains(spec.Prompt, "mabu queue add") || strings.Contains(spec.Prompt, "**When Done:**") {
		t.Fatalf("unconfigured work queue prompt must omit queue add:\n%s", spec.Prompt)
	}

	// 2. Tag queue words appear when set; task onDone="none" suppresses them.
	qTagWords, _ := st.Patch(ctx, qTag.Ref(), map[string]any{"words": "Post a summary page when finished."})
	spec = BuildWorkPrompt(ctx, st, qTagWords, tk)
	if !strings.Contains(spec.Prompt, "**When Done:** Post a summary page when finished.") {
		t.Fatalf("expected tag work queue words in prompt:\n%s", spec.Prompt)
	}
	tkSup, _ := st.Patch(ctx, tk.Ref(), map[string]any{"onDone": "none"})
	spec = BuildWorkPrompt(ctx, st, qTagWords, tkSup)
	if strings.Contains(spec.Prompt, "Post a summary page") || strings.Contains(spec.Prompt, "**When Done:**") {
		t.Fatalf("task onDone=none must suppress work queue words:\n%s", spec.Prompt)
	}

	// 3. Stall drain prompt honors release queue words when present and falls back to queue-id otherwise.
	qRel, _ := st.Create(ctx, "queue", "q-rel-words", map[string]any{
		"title":     "Custom Release Queue",
		"queueKind": "pipeline",
		"words":     "run custom-ship-script after commit.",
	})
	drainPrompt, _, _ := BuildStallDrainPrompt(ctx, st, qRel, nil)
	if !strings.Contains(drainPrompt, "run custom-ship-script after commit.") {
		t.Fatalf("expected custom release queue words in stall drain prompt:\n%s", drainPrompt)
	}
	qRelEmpty, _ := st.Patch(ctx, qRel.Ref(), map[string]any{"words": ""})
	drainFallback, _, _ := BuildStallDrainPrompt(ctx, st, qRelEmpty, nil)
	if !strings.Contains(drainFallback, "mabu queue add --queue-id q-rel-words --handoff <file>") {
		t.Fatalf("expected queue-id fallback in stall drain prompt:\n%s", drainFallback)
	}
}
