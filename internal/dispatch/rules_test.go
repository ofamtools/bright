package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
)

func newRuleTestEnv(t *testing.T) (*store.Store, *dispatch.Dispatcher) {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	return st, disp
}

func TestRuleStarterSeedsDisabledByDefault(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Verify noun:rule schema seeded.
	nounRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "rule"})
	if err != nil {
		t.Fatalf("expected noun:rule seeded: %v", err)
	}
	sc := nounRec.NounSchema()
	if sc.Icon != "⚡" || sc.Color != "amber" {
		t.Fatalf("unexpected noun:rule icon/color: %q / %q", sc.Icon, sc.Color)
	}

	// Verify all 3 starter rules exist and are strictly disabled by default.
	for _, id := range []string{"rule-done-summarize", "rule-lane-review-tag", "rule-blocked-priority"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "rule", ID: id})
		if err != nil {
			t.Fatalf("starter rule %s missing: %v", id, err)
		}
		if rec.BoolProp("enabled") {
			t.Fatalf("starter rule %s must be disabled by default", id)
		}
	}

	// Verify all 5 Wave 3A settings are seeded with default true.
	for _, sid := range []string{
		"rules.enabled",
		"ui.tasks_gutter_styling",
		"ui.tasks_keep_spacers",
		"ui.inline_autotag",
		"ui.copy_mode_inline",
	} {
		srec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: sid})
		if err != nil {
			t.Fatalf("setting %s missing: %v", sid, err)
		}
		if !srec.BoolProp("value") {
			t.Fatalf("setting %s expected default true, got %v", sid, srec.Props["value"])
		}
	}

	// With starter rules disabled, marking a task blocked must NOT change priority.
	tk, err := st.Create(ctx, "task", "task-optin", map[string]any{
		"title":    "Keep priority",
		"status":   "todo",
		"priority": "p2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": tk.ID, "key": "status", "value": "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("priority") != "p2" {
		t.Fatalf("disabled starter rule fired unexpectedly: priority=%q", got.StringProp("priority"))
	}
}

func TestRuleAfterTransitionAndMetadata(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Enable rule-blocked-priority via rule.toggle.
	toggleRes, err := disp.Execute(ctx, "rule.toggle", map[string]any{"id": "rule-blocked-priority"})
	if err != nil {
		t.Fatalf("rule.toggle failed: %v", err)
	}
	toggled, _ := toggleRes.Data.(domain.Record)
	if !toggled.BoolProp("enabled") {
		t.Fatalf("expected rule-blocked-priority enabled after toggle")
	}

	tk, err := st.Create(ctx, "task", "task-blk", map[string]any{
		"title":    "Waiting on API",
		"status":   "in_progress",
		"priority": "p2",
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := disp.Execute(ctx, "task.pick_status", map[string]any{
		"id": tk.ID, "status": "blocked",
	})
	if err != nil {
		t.Fatalf("task.pick_status failed: %v", err)
	}
	updated, ok := res.Data.(domain.Record)
	if !ok {
		t.Fatalf("expected updated record in result, got %T", res.Data)
	}
	if updated.StringProp("status") != "blocked" || updated.StringProp("priority") != "p0" {
		t.Fatalf("expected status=blocked & priority=p0, got status=%q priority=%q", updated.StringProp("status"), updated.StringProp("priority"))
	}

	// Verify non-destructive execution metadata on rule record.
	ruleRec, err := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-blocked-priority"})
	if err != nil {
		t.Fatal(err)
	}
	if ruleRec.IntProp("triggerCount") != 1 {
		t.Fatalf("expected triggerCount=1, got %d", ruleRec.IntProp("triggerCount"))
	}
	if strings.TrimSpace(ruleRec.StringProp("lastTriggeredAt")) == "" {
		t.Fatalf("expected lastTriggeredAt populated")
	}
	if ruleRec.StringProp("lastError") != "" {
		t.Fatalf("expected empty lastError, got %q", ruleRec.StringProp("lastError"))
	}
}

func TestRuleBeforeTransitionStopOnError(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	_, err := disp.Execute(ctx, "rule.create_guided", map[string]any{
		"id":          "rule-before-guard",
		"title":       "Guard task done",
		"targetKind":  "task",
		"property":    "status",
		"toValue":     "done",
		"phase":       "before",
		"action":      "nonexistent.guard_action",
		"enabled":     true,
		"stopOnError": true,
	})
	if err != nil {
		t.Fatalf("create before rule: %v", err)
	}

	tk, err := st.Create(ctx, "task", "task-guarded", map[string]any{
		"title":  "Guarded task",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": tk.ID, "key": "status", "value": "done",
	})
	if err == nil {
		t.Fatalf("expected before-phase stopOnError rule to block transition")
	}

	// Property must remain unchanged.
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("status") != "in_progress" {
		t.Fatalf("expected status unchanged (in_progress), got %q", got.StringProp("status"))
	}
	ruleRec, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-before-guard"})
	if ruleRec.IntProp("triggerCount") != 1 || ruleRec.StringProp("lastError") == "" {
		t.Fatalf("expected error metadata recorded on before rule, got count=%d err=%q", ruleRec.IntProp("triggerCount"), ruleRec.StringProp("lastError"))
	}
}

func TestRuleGlobalOptOutSetting(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	_, _ = disp.Execute(ctx, "rule.toggle", map[string]any{"id": "rule-blocked-priority", "enabled": true})
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "rules.enabled"}, "value", false)

	tk, _ := st.Create(ctx, "task", "task-global-off", map[string]any{
		"title":    "Global off",
		"status":   "todo",
		"priority": "p3",
	})
	_, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": tk.ID, "key": "status", "value": "blocked",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("priority") != "p3" {
		t.Fatalf("expected global rules.enabled=false to suppress rules, got priority=%q", got.StringProp("priority"))
	}
}

func TestRuleRecursionDepthAndCycleProtection(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Create a 2-rule ping-pong cycle: todo -> review -> todo.
	_, err := disp.Execute(ctx, "rule.create_guided", map[string]any{
		"id":         "rule-ping",
		"targetKind": "task",
		"property":   "status",
		"toValue":    "review",
		"action":     "record.set",
		"actionArgs": map[string]any{"kind": "$kind", "id": "$id", "key": "status", "value": "todo"},
		"enabled":    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = disp.Execute(ctx, "rule.create_guided", map[string]any{
		"id":         "rule-pong",
		"targetKind": "task",
		"property":   "status",
		"toValue":    "todo",
		"action":     "record.set",
		"actionArgs": map[string]any{"kind": "$kind", "id": "$id", "key": "status", "value": "review"},
		"enabled":    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	tk, _ := st.Create(ctx, "task", "task-cycle", map[string]any{
		"title":  "Cycle test",
		"status": "in_progress",
	})
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": tk.ID, "key": "status", "value": "review",
	}); err != nil {
		t.Fatalf("cycle transition failed: %v", err)
	}

	pingRec, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-ping"})
	pongRec, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-pong"})
	total := pingRec.IntProp("triggerCount") + pongRec.IntProp("triggerCount")
	if total == 0 || total > 3 {
		t.Fatalf("expected bounded cycle triggers (1..3), got ping=%d pong=%d", pingRec.IntProp("triggerCount"), pongRec.IntProp("triggerCount"))
	}
}

func TestRuleToggleTestAndGuidedCreateActions(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Missing fields -> returns UIEffect to launch guided picker.
	uiRes, err := disp.Execute(ctx, "rule.create_guided", map[string]any{})
	if err != nil {
		t.Fatalf("rule.create_guided headless UIEffect failed: %v", err)
	}
	if uiRes.UIEffect != "rule.create_guided" {
		t.Fatalf("expected UIEffect=rule.create_guided, got %q", uiRes.UIEffect)
	}

	// Dry-run starter disabled rule via rule.test (must have ZERO side effects).
	testRes, err := disp.Execute(ctx, "rule.test", map[string]any{
		"id":       "rule-blocked-priority",
		"recordId": "task-99",
		"title":    "Blocked deploy",
	})
	if err != nil {
		t.Fatalf("rule.test failed: %v", err)
	}
	payload, ok := testRes.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload from rule.test, got %T", testRes.Data)
	}
	if payload["patternMatches"] != true || payload["matches"] != false || payload["actionValid"] != true {
		t.Fatalf("unexpected dry-run verdict for disabled rule: %#v", payload)
	}
	expanded, _ := payload["expandedArgs"].(map[string]any)
	if expanded["kind"] != "task" || expanded["id"] != "task-99" || expanded["value"] != "p0" {
		t.Fatalf("unexpected expandedArgs: %#v", expanded)
	}
	// Trigger count must remain 0 after dry-run.
	ruleRec, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-blocked-priority"})
	if ruleRec.IntProp("triggerCount") != 0 {
		t.Fatalf("dry-run must not increment triggerCount, got %d", ruleRec.IntProp("triggerCount"))
	}
}

func TestRuleDoneAndLaneReviewStarters(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Force heuristic summary mode so tests run deterministically with zero external CLI calls.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "summary.mode"}, "value", "heuristic")

	_, _ = disp.Execute(ctx, "rule.toggle", map[string]any{"id": "rule-done-summarize", "enabled": true})
	_, _ = disp.Execute(ctx, "rule.toggle", map[string]any{"id": "rule-lane-review-tag", "enabled": true})

	tk, _ := st.Create(ctx, "task", "task-done-sum", map[string]any{
		"title":  "Complete rules engine",
		"status": "in_progress",
	})
	if _, err := disp.Execute(ctx, "task.complete", map[string]any{"id": tk.ID}); err != nil {
		t.Fatalf("task.complete failed: %v", err)
	}
	doneRule, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-done-summarize"})
	if doneRule.IntProp("triggerCount") != 1 || doneRule.StringProp("lastError") != "" {
		t.Fatalf("expected rule-done-summarize triggered cleanly, got count=%d err=%q", doneRule.IntProp("triggerCount"), doneRule.StringProp("lastError"))
	}

	ln, _ := st.Create(ctx, "lane", "lane-rev-sum", map[string]any{
		"title":      "Wave 3A Rules",
		"laneStatus": "running",
	})
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "lane", "id": ln.ID, "key": "laneStatus", "value": "review",
	}); err != nil {
		t.Fatalf("lane review transition failed: %v", err)
	}
	laneRule, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-lane-review-tag"})
	if laneRule.IntProp("triggerCount") != 1 || laneRule.StringProp("lastError") != "" {
		t.Fatalf("expected rule-lane-review-tag triggered cleanly, got count=%d err=%q", laneRule.IntProp("triggerCount"), laneRule.StringProp("lastError"))
	}
}

func TestRuleScopedProjectTagsAndOneShotAutoDisable(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	projA, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	projB, _ := st.Create(ctx, "project", "proj-b", map[string]any{"title": "Beta"})

	_, err := disp.Execute(ctx, "rule.create_guided", map[string]any{
		"id":         "rule-scoped-oneshot",
		"title":      "Tag Alpha urgent done once",
		"targetKind": "task",
		"projectId":  projA.ID,
		"targetTags": "urgent",
		"property":   "status",
		"toValue":    "done",
		"action":     "record.set",
		"actionArgs": map[string]any{"kind": "$kind", "id": "$id", "key": "summary", "value": "scoped:$projectId"},
		"enabled":    true,
		"oneShot":    true,
	})
	if err != nil {
		t.Fatalf("create scoped rule: %v", err)
	}

	// Wrong project must not match.
	tkOther, _ := st.Create(ctx, "task", "tk-other-proj", map[string]any{
		"title":     "Other",
		"status":    "in_progress",
		"projectId": projB.ID,
		"tags":      []string{"urgent"},
	})
	if _, err := disp.Execute(ctx, "task.complete", map[string]any{"id": tkOther.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Get(ctx, tkOther.Ref()); got.StringProp("summary") != "" {
		t.Fatalf("wrong project should not trigger rule, got summary=%q", got.StringProp("summary"))
	}

	// Matching project + tag triggers once and auto-disables (oneShot).
	tkMatch, _ := st.Create(ctx, "task", "tk-match-proj", map[string]any{
		"title":     "Match",
		"status":    "in_progress",
		"projectId": projA.ID,
		"tags":      []string{"urgent"},
	})
	if _, err := disp.Execute(ctx, "task.complete", map[string]any{"id": tkMatch.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Get(ctx, tkMatch.Ref()); got.StringProp("summary") != "scoped:proj-a" {
		t.Fatalf("expected scoped rule to set summary, got %q", got.StringProp("summary"))
	}
	ruleRec, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "rule-scoped-oneshot"})
	if ruleRec.BoolProp("enabled") || ruleRec.IntProp("triggerCount") != 1 {
		t.Fatalf("expected oneShot rule disabled with triggerCount=1, got enabled=%v count=%d", ruleRec.BoolProp("enabled"), ruleRec.IntProp("triggerCount"))
	}
}

func TestRuleFiresOnCoordinationDoneAndPaneIdleHook(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)
	sigs := signals.NewExtractor(st)
	disp.SetSignals(sigs)

	// 1. coordination.done routes lane status patch through patchWithRules.
	lane, _ := st.Create(ctx, "lane", "lane-coord-rule", map[string]any{
		"title":      "Coord Lane",
		"laneStatus": "running",
	})
	_, err := disp.Execute(ctx, "rule.create_guided", map[string]any{
		"id":         "rule-lane-done",
		"targetKind": "lane",
		"targetId":   lane.ID,
		"property":   "laneStatus",
		"toValue":    "done",
		"action":     "record.set",
		"actionArgs": map[string]any{"kind": "lane", "id": "$laneId", "key": "summary", "value": "rule-fired"},
		"enabled":    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "coordination.done", map[string]any{"laneId": lane.ID}); err != nil {
		t.Fatalf("coordination.done failed: %v", err)
	}
	if got, _ := st.Get(ctx, lane.Ref()); got.StringProp("summary") != "rule-fired" {
		t.Fatalf("expected coordination.done to trigger lane rule, got summary=%q", got.StringProp("summary"))
	}

	// 2. pane.notify_done rule fires via signals.IngestHook when pane transitions running -> idle and disables itself.
	pane, _ := st.Create(ctx, "pane", "pane-watch-1", map[string]any{
		"title":     "Worker Pane",
		"runStatus": "running",
	})
	if _, err := disp.Execute(ctx, "pane.notify_done", map[string]any{
		"id":      pane.ID,
		"message": "Worker pane done",
	}); err != nil {
		t.Fatalf("pane.notify_done failed: %v", err)
	}
	paneAfterNotify, _ := st.Get(ctx, pane.Ref())
	ruleID := paneAfterNotify.StringProp("notifyDoneRuleId")
	if ruleID == "" {
		t.Fatalf("expected notifyDoneRuleId on pane")
	}

	sigs.IngestHook(ctx, signals.HookEvent{
		PaneID:  pane.ID,
		State:   "done",
		Summary: "All finished",
	})

	ruleAfter, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: ruleID})
	if ruleAfter.IntProp("triggerCount") != 1 || ruleAfter.BoolProp("enabled") {
		t.Fatalf("expected pane.notify_done oneShot rule fired once and disabled, got count=%d enabled=%v err=%q",
			ruleAfter.IntProp("triggerCount"), ruleAfter.BoolProp("enabled"), ruleAfter.StringProp("lastError"))
	}

	// 3. Opting out via rules.trigger_on_pane_idle=false suppresses hook-driven transitions.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "rules.trigger_on_pane_idle"}, "value", false)
	_, _ = st.SetProperty(ctx, ruleAfter.Ref(), "enabled", true)
	_, _ = st.SetProperty(ctx, pane.Ref(), "runStatus", "running")
	sigs.IngestHook(ctx, signals.HookEvent{PaneID: pane.ID, State: "done"})
	ruleStill, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: ruleID})
	if ruleStill.IntProp("triggerCount") != 1 {
		t.Fatalf("expected rules.trigger_on_pane_idle=false to suppress pane idle rule, got count=%d", ruleStill.IntProp("triggerCount"))
	}
}
