package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const maxRuleDepth = 3

type ruleDepthKey struct{}
type ruleVisitedKey struct{}

// RuleDepth returns the current property-transition rule recursion depth from ctx.
func RuleDepth(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	if depth, ok := ctx.Value(ruleDepthKey{}).(int); ok {
		return depth
	}
	return 0
}

func withRuleStep(ctx context.Context, visitKey string) (context.Context, bool) {
	depth := RuleDepth(ctx)
	if depth >= maxRuleDepth {
		return ctx, false
	}
	visited, _ := ctx.Value(ruleVisitedKey{}).(map[string]bool)
	if visited != nil && visited[visitKey] {
		return ctx, false
	}
	nextVisited := make(map[string]bool, len(visited)+1)
	maps.Copy(nextVisited, visited)
	nextVisited[visitKey] = true
	nextCtx := context.WithValue(ctx, ruleDepthKey{}, depth+1)
	nextCtx = context.WithValue(nextCtx, ruleVisitedKey{}, nextVisited)
	return nextCtx, true
}

func (d *Dispatcher) rulesEnabled(ctx context.Context) bool {
	return d.store != nil && d.store.SettingBool(ctx, "rules.enabled", true)
}

func (d *Dispatcher) matchingRules(ctx context.Context, tr domain.PropertyTransition) []domain.RuleSpec {
	if d.store == nil {
		return nil
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "rule"})
	if err != nil || len(recs) == 0 {
		return nil
	}
	var out []domain.RuleSpec
	for _, rec := range recs {
		spec := domain.ParseRuleSpec(rec)
		if domain.RuleMatchesTransition(spec, tr) {
			out = append(out, spec)
		}
	}
	domain.SortRuleSpecs(out)
	return out
}

func (d *Dispatcher) beforeTransition(ctx context.Context, tr domain.PropertyTransition) error {
	tr.Phase = domain.RulePhaseBefore
	return d.runTransitionRules(ctx, tr)
}

func (d *Dispatcher) afterTransition(ctx context.Context, tr domain.PropertyTransition) {
	tr.Phase = domain.RulePhaseAfter
	_ = d.runTransitionRules(ctx, tr)
}

func (d *Dispatcher) enrichTransition(ctx context.Context, tr domain.PropertyTransition) domain.PropertyTransition {
	if d.store == nil || strings.TrimSpace(tr.Kind) == "" || strings.TrimSpace(tr.ID) == "" {
		return tr
	}
	switch tr.Kind {
	case "task":
		tr.TaskID = cmp.Or(tr.TaskID, tr.ID)
	case "lane":
		tr.LaneID = cmp.Or(tr.LaneID, tr.ID)
	case "repo":
		tr.RepoID = cmp.Or(tr.RepoID, tr.ID)
	case "pane":
		tr.PaneID = cmp.Or(tr.PaneID, tr.ID)
	case "project":
		tr.ProjectID = cmp.Or(tr.ProjectID, tr.ID)
	}
	resolveProject := func(rec domain.Record) string {
		if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
			return pid
		}
		if rels, err := d.store.Related(ctx, rec.Ref(), ""); err == nil {
			for _, rel := range rels {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == rec.Ref() {
					other = rel.From
				}
				if other.Kind == "project" && other.ID != "" {
					return other.ID
				}
			}
		}
		return ""
	}
	resolveWorktreeRepo := func(rec domain.Record) string {
		wtID := strings.TrimSpace(rec.StringProp("worktreeId"))
		if wtID == "" {
			return ""
		}
		if wt, err := d.store.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID}); err == nil {
			return strings.TrimSpace(wt.StringProp("repoId"))
		}
		return ""
	}

	if rec, err := d.store.Get(ctx, domain.Ref{Kind: tr.Kind, ID: tr.ID}); err == nil {
		tr.Title = cmp.Or(tr.Title, rec.Title())
		tr.ProjectID = cmp.Or(tr.ProjectID, resolveProject(rec))
		tr.LaneID = cmp.Or(tr.LaneID, strings.TrimSpace(rec.StringProp("laneId")))
		tr.RepoID = cmp.Or(tr.RepoID, strings.TrimSpace(rec.StringProp("repoId")), resolveWorktreeRepo(rec))
		tr.PaneID = cmp.Or(tr.PaneID, strings.TrimSpace(rec.StringProp("paneId")))
		tr.TaskID = cmp.Or(tr.TaskID, strings.TrimSpace(rec.StringProp("taskId")))
		if len(tr.Tags) == 0 {
			tr.Tags = rec.Tags()
		}
	}
	if tr.LaneID != "" && tr.Kind != "lane" && (tr.RepoID == "" || tr.ProjectID == "") {
		if laneRec, err := d.store.Get(ctx, domain.Ref{Kind: "lane", ID: tr.LaneID}); err == nil {
			tr.RepoID = cmp.Or(tr.RepoID, strings.TrimSpace(laneRec.StringProp("repoId")), resolveWorktreeRepo(laneRec))
			tr.ProjectID = cmp.Or(tr.ProjectID, resolveProject(laneRec))
		}
	}
	if tr.TaskID != "" && tr.Kind != "task" && tr.ProjectID == "" {
		if taskRec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: tr.TaskID}); err == nil {
			tr.ProjectID = cmp.Or(tr.ProjectID, resolveProject(taskRec))
		}
	}
	return tr
}

// AfterExternalTransition evaluates after-phase rules for property transitions
// persisted outside Dispatcher (such as pane runStatus updates from hook signals).
func (d *Dispatcher) AfterExternalTransition(ctx context.Context, tr domain.PropertyTransition) {
	if d == nil {
		return
	}
	d.afterTransition(ctx, tr)
}

func (d *Dispatcher) runTransitionRules(ctx context.Context, tr domain.PropertyTransition) error {
	if !d.rulesEnabled(ctx) {
		return nil
	}
	if RuleDepth(ctx) >= maxRuleDepth {
		return nil
	}
	if strings.EqualFold(tr.Kind, "rule") && domain.IsRuleMetadataProp(tr.Property) {
		return nil
	}
	tr = d.enrichTransition(ctx, tr)
	matched := d.matchingRules(ctx, tr)
	if len(matched) == 0 {
		return nil
	}
	for _, rule := range matched {
		visitKey := rule.ID + "|" + tr.Kind + ":" + tr.ID + "|" + tr.Property + "|" + tr.Phase
		nextCtx, ok := withRuleStep(domain.WithOrigin(ctx, "Rule: "+rule.Title), visitKey)
		if !ok {
			continue
		}
		expanded := domain.ExpandRuleArgs(rule.ActionArgs, tr)
		_, execErr := d.Execute(nextCtx, rule.Action, expanded)
		d.recordRuleExecution(ctx, rule.ID, rule.OneShot, execErr)
		if execErr != nil && rule.StopOnError {
			if tr.Phase == domain.RulePhaseBefore {
				return fmt.Errorf("rule %s blocked %s.%s transition: %w", rule.ID, tr.Kind, tr.Property, execErr)
			}
			return nil
		}
	}
	return nil
}

// recordRuleExecution writes lastTriggeredAt, triggerCount, and lastError (plus
// enabled=false for one-shot rules) directly through store.Patch so telemetry
// writes never re-trigger property-transition rules.
func (d *Dispatcher) recordRuleExecution(ctx context.Context, ruleID string, oneShot bool, execErr error) {
	if d.store == nil || strings.TrimSpace(ruleID) == "" {
		return
	}
	ref := domain.Ref{Kind: "rule", ID: ruleID}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		return
	}
	errMsg := ""
	if execErr != nil {
		errMsg = execErr.Error()
	}
	patch := map[string]any{
		"lastTriggeredAt": time.Now().UTC().Format(time.RFC3339),
		"triggerCount":    rec.IntProp("triggerCount") + 1,
		"lastError":       errMsg,
	}
	if oneShot {
		patch["enabled"] = false
	}
	_, _ = d.store.Patch(ctx, ref, patch)
}

// setPropertyWithRules executes beforeTransition hooks, commits store.SetProperty,
// executes afterTransition hooks, and returns the latest record state.
func (d *Dispatcher) setPropertyWithRules(ctx context.Context, ref domain.Ref, key string, value any) (domain.Record, error) {
	beforeRec, beforeErr := d.store.Get(ctx, ref)
	if beforeErr == nil {
		fromVal := beforeRec.StringProp(key)
		toVal := domain.FormatValue(value)
		if fromVal != toVal {
			if err := d.beforeTransition(ctx, domain.PropertyTransition{
				Kind:      ref.Kind,
				ID:        ref.ID,
				Title:     beforeRec.Title(),
				Property:  key,
				FromValue: fromVal,
				ToValue:   toVal,
			}); err != nil {
				return domain.Record{}, err
			}
		}
	}
	updated, err := d.store.SetProperty(ctx, ref, key, value)
	if err != nil {
		return domain.Record{}, err
	}
	if beforeErr == nil {
		fromVal := beforeRec.StringProp(key)
		toVal := updated.StringProp(key)
		if fromVal != toVal {
			d.afterTransition(ctx, domain.PropertyTransition{
				Kind:      ref.Kind,
				ID:        ref.ID,
				Title:     updated.Title(),
				Property:  key,
				FromValue: fromVal,
				ToValue:   toVal,
			})
			if fresh, ferr := d.store.Get(ctx, ref); ferr == nil {
				updated = fresh
			}
		}
	}
	return updated, nil
}

// patchWithRules wraps a multi-property store.Patch with deterministic before/after
// transition rule hooks for every changed property.
func (d *Dispatcher) patchWithRules(ctx context.Context, ref domain.Ref, patch map[string]any) (domain.Record, error) {
	if len(patch) == 0 {
		return d.store.Patch(ctx, ref, patch)
	}
	beforeRec, beforeErr := d.store.Get(ctx, ref)
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var transitions []domain.PropertyTransition
	if beforeErr == nil {
		for _, k := range keys {
			fromVal := beforeRec.StringProp(k)
			toVal := domain.FormatValue(patch[k])
			if fromVal == toVal {
				continue
			}
			tr := domain.PropertyTransition{
				Kind:      ref.Kind,
				ID:        ref.ID,
				Title:     beforeRec.Title(),
				Property:  k,
				FromValue: fromVal,
				ToValue:   toVal,
			}
			if err := d.beforeTransition(ctx, tr); err != nil {
				return domain.Record{}, err
			}
			transitions = append(transitions, tr)
		}
	}

	updated, err := d.store.Patch(ctx, ref, patch)
	if err != nil {
		return domain.Record{}, err
	}
	if len(transitions) > 0 {
		for _, tr := range transitions {
			tr.Title = updated.Title()
			tr.ToValue = updated.StringProp(tr.Property)
			if tr.FromValue != tr.ToValue {
				d.afterTransition(ctx, tr)
			}
		}
		if fresh, ferr := d.store.Get(ctx, ref); ferr == nil {
			updated = fresh
		}
	}
	return updated, nil
}

func (d *Dispatcher) dispatchRuleAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "rule.create_guided":
		targetKind := strArg(args, "targetKind")
		property := strArg(args, "property")
		toValue := strArg(args, "toValue")
		action := strArg(args, "action")
		if targetKind == "" || property == "" || toValue == "" || action == "" {
			return Result{
				ActionID: actionID,
				Message:  "Open guided rule creator",
				UIEffect: actionID,
				Meta:     args,
			}, nil
		}
		title := strArg(args, "title")
		if title == "" {
			title = fmt.Sprintf("When %s.%s -> %s: %s", targetKind, property, toValue, action)
		}
		prio := intArg(args, "priority")
		if prio == 0 {
			prio = 50
		}
		props := map[string]any{
			"title":        title,
			"description":  strArg(args, "description"),
			"enabled":      boolArg(args, "enabled", true),
			"targetKind":   targetKind,
			"property":     property,
			"fromValue":    strArg(args, "fromValue"),
			"toValue":      toValue,
			"phase":        domain.NormalizeRulePhase(strArg(args, "phase")),
			"action":       action,
			"actionArgs":   jsonMapArg(args, "actionArgs"),
			"priority":     prio,
			"stopOnError":  boolArg(args, "stopOnError", false),
			"oneShot":      boolArg(args, "oneShot", false),
			"triggerCount": 0,
		}
		if v := strArg(args, "targetId"); v != "" {
			props["targetId"] = v
		}
		if v := strArg(args, "projectId"); v != "" {
			props["projectId"] = v
		}
		if v := strArg(args, "laneId"); v != "" {
			props["laneId"] = v
		}
		if v := strArg(args, "repoId"); v != "" {
			props["repoId"] = v
		}
		if tags := parseStringListArg(args["targetTags"]); len(tags) > 0 {
			props["targetTags"] = tags
		}
		rec, err := d.store.Create(ctx, "rule", strArg(args, "id"), props)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Created rule %s (%s.%s -> %s)", rec.Title(), targetKind, property, toValue),
			Done:     rec,
		}, nil

	case "rule.test":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "rule", ID: id})
		if err != nil {
			return Result{}, err
		}
		spec := domain.ParseRuleSpec(rec)

		sampleKind := strArg(args, "kind")
		if sampleKind == "" {
			if spec.TargetKind != "" && spec.TargetKind != "*" {
				sampleKind = spec.TargetKind
			} else {
				sampleKind = "task"
			}
		}
		sampleProp := strArg(args, "property")
		if sampleProp == "" {
			if spec.Property != "" && spec.Property != "*" {
				sampleProp = spec.Property
			} else {
				sampleProp = "status"
			}
		}
		sampleFrom := strArg(args, "fromValue")
		if sampleFrom == "" && spec.FromValue != "" && spec.FromValue != "*" {
			sampleFrom = spec.FromValue
		}
		sampleTo := strArg(args, "toValue")
		if sampleTo == "" {
			if spec.ToValue != "" && spec.ToValue != "*" {
				sampleTo = spec.ToValue
			} else {
				sampleTo = "done"
			}
		}
		_, hasRecordID := args["recordId"]
		sampleID := strArg(args, "recordId")
		if sampleID == "" {
			if spec.TargetID != "" && spec.TargetID != "*" {
				sampleID = spec.TargetID
			} else {
				sampleID = "sample-1"
			}
		}
		tr := domain.PropertyTransition{
			Kind:      sampleKind,
			ID:        sampleID,
			Title:     cmp.Or(strArg(args, "title"), "Sample Record"),
			Property:  sampleProp,
			FromValue: sampleFrom,
			ToValue:   sampleTo,
			Phase:     domain.NormalizeRulePhase(cmp.Or(strArg(args, "phase"), spec.Phase)),
			ProjectID: strArg(args, "projectId"),
			LaneID:    strArg(args, "laneId"),
			RepoID:    strArg(args, "repoId"),
			PaneID:    strArg(args, "paneId"),
			TaskID:    strArg(args, "taskId"),
			Tags:      parseStringListArg(args["tags"]),
		}
		if len(tr.Tags) == 0 {
			tr.Tags = parseStringListArg(args["targetTags"])
		}
		if hasRecordID && d.store != nil {
			if _, gerr := d.store.Get(ctx, domain.Ref{Kind: tr.Kind, ID: tr.ID}); gerr == nil {
				tr = d.enrichTransition(ctx, tr)
			}
		} else if !hasRecordID {
			if _, ok := args["projectId"]; !ok && spec.ProjectID != "" && spec.ProjectID != "*" {
				tr.ProjectID = spec.ProjectID
			}
			if _, ok := args["laneId"]; !ok && spec.LaneID != "" && spec.LaneID != "*" {
				tr.LaneID = spec.LaneID
			}
			if _, ok := args["repoId"]; !ok && spec.RepoID != "" && spec.RepoID != "*" {
				tr.RepoID = spec.RepoID
			}
			if _, ok := args["tags"]; !ok {
				if _, ok2 := args["targetTags"]; !ok2 && len(spec.TargetTags) > 0 {
					tr.Tags = append([]string(nil), spec.TargetTags...)
				}
			}
		}
		globalEnabled := d.rulesEnabled(ctx)
		patternMatches := domain.RuleMatchesPattern(spec, tr)
		wouldTrigger := globalEnabled && domain.RuleMatchesTransition(spec, tr)
		expanded := domain.ExpandRuleArgs(spec.ActionArgs, tr)
		_, actionValid := d.ResolveActionSpec(ctx, spec.Action)

		verdict := "no match"
		if wouldTrigger {
			verdict = fmt.Sprintf("MATCH -> %s", spec.Action)
		} else if patternMatches && !spec.Enabled {
			verdict = fmt.Sprintf("pattern matches (rule disabled) -> %s", spec.Action)
		} else if patternMatches && !globalEnabled {
			verdict = fmt.Sprintf("pattern matches (rules.enabled=false) -> %s", spec.Action)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Dry-run %s: %s", spec.Title, verdict),
			Data: map[string]any{
				"ruleId":         spec.ID,
				"title":          spec.Title,
				"enabled":        spec.Enabled,
				"globalEnabled":  globalEnabled,
				"patternMatches": patternMatches,
				"matches":        wouldTrigger,
				"action":         spec.Action,
				"actionValid":    actionValid,
				"expandedArgs":   expanded,
				"transition":     tr,
			},
		}, nil
	}
	return Result{}, fmt.Errorf("unknown rule action %q", actionID)
}
