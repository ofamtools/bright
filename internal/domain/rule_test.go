package domain

import (
	"reflect"
	"testing"
)

func TestRuleParseSpecDefaultsAndJSONArgs(t *testing.T) {
	// Missing enabled must default strictly to false (opt-in) and phase to "after".
	rec := Record{
		ID:   "rule-1",
		Kind: "rule",
		Props: map[string]any{
			"title":      "Escalate blocked",
			"targetKind": "task",
			"property":   "status",
			"toValue":    "blocked",
			"action":     "record.set",
			"actionArgs": `{"kind":"$kind","id":"$id","key":"priority","value":"p0"}`,
			"priority":   60,
		},
	}
	spec := ParseRuleSpec(rec)
	if spec.Enabled {
		t.Fatalf("expected default Enabled=false, got true")
	}
	if spec.Phase != RulePhaseAfter {
		t.Fatalf("expected default Phase=%q, got %q", RulePhaseAfter, spec.Phase)
	}
	if spec.ActionArgs["key"] != "priority" || spec.ActionArgs["value"] != "p0" {
		t.Fatalf("unexpected parsed actionArgs: %#v", spec.ActionArgs)
	}
	if spec.Priority != 60 {
		t.Fatalf("expected priority 60, got %d", spec.Priority)
	}

	// Explicit enabled=true and phase=before.
	rec.Props["enabled"] = true
	rec.Props["phase"] = "BEFORE"
	rec.Props["stopOnError"] = true
	spec2 := rec.RuleSpec()
	if !spec2.Enabled || spec2.Phase != RulePhaseBefore || !spec2.StopOnError {
		t.Fatalf("unexpected parsed spec2: %+v", spec2)
	}
}

func TestRuleMatchesTransition(t *testing.T) {
	base := RuleSpec{
		ID:         "r1",
		Enabled:    true,
		TargetKind: "task",
		Property:   "status",
		FromValue:  "in_progress",
		ToValue:    "done",
		Phase:      RulePhaseAfter,
		Action:     "summary.refresh",
	}
	tr := PropertyTransition{
		Kind:      "task",
		ID:        "task-1",
		Title:     "Ship feature",
		Property:  "status",
		FromValue: "in_progress",
		ToValue:   "done",
		Phase:     RulePhaseAfter,
	}

	if !RuleMatchesTransition(base, tr) {
		t.Fatalf("expected exact rule to match transition")
	}

	// Disabled rule must NEVER match RuleMatchesTransition, even when pattern matches.
	disabled := base
	disabled.Enabled = false
	if RuleMatchesTransition(disabled, tr) {
		t.Fatalf("disabled rule must not match RuleMatchesTransition")
	}
	if !RuleMatchesPattern(disabled, tr) {
		t.Fatalf("disabled rule should still match RuleMatchesPattern for dry-run")
	}

	// No-op transition (from == to) must not match.
	noop := tr
	noop.FromValue = "done"
	noop.ToValue = "done"
	if RuleMatchesTransition(base, noop) {
		t.Fatalf("no-op transition must not match")
	}

	// Phase mismatch must not match.
	beforeTr := tr
	beforeTr.Phase = RulePhaseBefore
	if RuleMatchesTransition(base, beforeTr) {
		t.Fatalf("after rule must not match before transition")
	}

	// Wildcards on targetKind, property, fromValue, toValue.
	wild := RuleSpec{
		ID:         "r-wild",
		Enabled:    true,
		TargetKind: "*",
		Property:   "*",
		FromValue:  "",
		ToValue:    "*",
		Phase:      RulePhaseAfter,
		Action:     "summary.refresh",
	}
	if !RuleMatchesTransition(wild, tr) {
		t.Fatalf("wildcard rule should match domain transition")
	}
	// Wildcard targetKind="*" must never match kind="rule" itself.
	ruleTr := PropertyTransition{
		Kind:      "rule",
		ID:        "r-wild",
		Property:  "enabled",
		FromValue: "false",
		ToValue:   "true",
		Phase:     RulePhaseAfter,
	}
	if RuleMatchesTransition(wild, ruleTr) {
		t.Fatalf("wildcard rule must not match kind=rule")
	}
	// Explicit kind="rule" must still never match execution telemetry props.
	metaRule := wild
	metaRule.TargetKind = "rule"
	for _, metaProp := range []string{"lastTriggeredAt", "triggerCount", "lastError"} {
		metaTr := PropertyTransition{
			Kind:      "rule",
			ID:        "r1",
			Property:  metaProp,
			FromValue: "0",
			ToValue:   "1",
			Phase:     RulePhaseAfter,
		}
		if RuleMatchesTransition(metaRule, metaTr) {
			t.Fatalf("rule metadata prop %q must never trigger rules", metaProp)
		}
	}
}

func TestRuleExpandArgsSinglePass(t *testing.T) {
	tr := PropertyTransition{
		Kind:      "task",
		ID:        "task-42",
		Title:     "Fix $id and $from bug", // contains literal template tokens!
		Property:  "status",
		FromValue: "in_progress",
		ToValue:   "done",
	}
	in := map[string]any{
		"kind":   "$kind",
		"id":     "$id",
		"msg":    "$title: $property changed $from -> $to",
		"nested": map[string]any{"ref": "$kind:$id"},
		"tags":   []string{"$kind", "$to"},
		"list":   []any{"$property", 7, true},
		"count":  3,
	}
	got := ExpandRuleArgs(in, tr)

	// Input map must not be mutated.
	if in["id"] != "$id" {
		t.Fatalf("input map was mutated: %#v", in)
	}
	if got["kind"] != "task" || got["id"] != "task-42" {
		t.Fatalf("unexpected kind/id expansion: %#v", got)
	}
	// Title containing "$id" and "$from" must NOT be double-expanded!
	wantMsg := "Fix $id and $from bug: status changed in_progress -> done"
	if got["msg"] != wantMsg {
		t.Fatalf("single-pass expansion failed:\ngot:  %q\nwant: %q", got["msg"], wantMsg)
	}
	if nested, ok := got["nested"].(map[string]any); !ok || nested["ref"] != "task:task-42" {
		t.Fatalf("unexpected nested expansion: %#v", got["nested"])
	}
	if !reflect.DeepEqual(got["tags"], []string{"task", "done"}) {
		t.Fatalf("unexpected []string expansion: %#v", got["tags"])
	}
	if !reflect.DeepEqual(got["list"], []any{"status", 7, true}) {
		t.Fatalf("unexpected []any expansion: %#v", got["list"])
	}
	if got["count"] != 3 {
		t.Fatalf("expected scalar preserved, got %#v", got["count"])
	}
}

func TestRuleSortSpecs(t *testing.T) {
	rules := []RuleSpec{
		{ID: "rule-b", Priority: 50},
		{ID: "rule-a", Priority: 50},
		{ID: "rule-hi", Priority: 90},
		{ID: "rule-lo", Priority: 10},
	}
	SortRuleSpecs(rules)
	got := []string{rules[0].ID, rules[1].ID, rules[2].ID, rules[3].ID}
	want := []string{"rule-hi", "rule-a", "rule-b", "rule-lo"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SortRuleSpecs order = %v, want %v", got, want)
	}
}

func TestRuleScopedMatchingAndExpandedScopeTokens(t *testing.T) {
	rec := Record{
		ID:   "rule-scoped",
		Kind: "rule",
		Props: map[string]any{
			"title":      "Scoped notify",
			"enabled":    true,
			"targetKind": "pane",
			"targetId":   "pane-7",
			"projectId":  "proj-1",
			"laneId":     "lane-2",
			"repoId":     "repo-3",
			"targetTags": "Urgent, #release",
			"oneShot":    true,
			"property":   "runStatus",
			"toValue":    "idle",
			"action":     "message.send",
			"actionArgs": map[string]any{
				"paneId": "$paneId",
				"text":   "$id $taskId $laneId $repoId $projectId",
			},
		},
	}
	spec := ParseRuleSpec(rec)
	if spec.TargetID != "pane-7" || spec.ProjectID != "proj-1" || spec.LaneID != "lane-2" || spec.RepoID != "repo-3" || !spec.OneShot {
		t.Fatalf("unexpected parsed scope fields: %+v", spec)
	}
	if !reflect.DeepEqual(spec.TargetTags, []string{"Urgent", "release"}) {
		t.Fatalf("unexpected TargetTags: %v", spec.TargetTags)
	}

	matching := PropertyTransition{
		Kind:      "pane",
		ID:        "pane-7",
		Title:     "Worker",
		Property:  "runStatus",
		FromValue: "running",
		ToValue:   "idle",
		Phase:     RulePhaseAfter,
		ProjectID: "proj-1",
		LaneID:    "lane-2",
		RepoID:    "repo-3",
		PaneID:    "pane-7",
		TaskID:    "task-9",
		Tags:      []string{"release", "urgent", "extra"},
	}
	if !RuleMatchesTransition(spec, matching) {
		t.Fatalf("expected scoped rule to match transition")
	}

	// Each scope dimension must reject mismatches.
	cases := []struct {
		name string
		edit func(*PropertyTransition)
	}{
		{"targetId", func(tr *PropertyTransition) { tr.ID = "pane-other" }},
		{"projectId", func(tr *PropertyTransition) { tr.ProjectID = "proj-other" }},
		{"laneId", func(tr *PropertyTransition) { tr.LaneID = "lane-other" }},
		{"repoId", func(tr *PropertyTransition) { tr.RepoID = "repo-other" }},
		{"targetTags", func(tr *PropertyTransition) { tr.Tags = []string{"urgent"} }},
	}
	for _, tc := range cases {
		tr := matching
		tc.edit(&tr)
		if RuleMatchesTransition(spec, tr) {
			t.Errorf("expected mismatch on %s", tc.name)
		}
	}

	expanded := ExpandRuleArgs(spec.ActionArgs, matching)
	if expanded["paneId"] != "pane-7" || expanded["text"] != "pane-7 task-9 lane-2 repo-3 proj-1" {
		t.Fatalf("unexpected expanded scope tokens: %#v", expanded)
	}
}
