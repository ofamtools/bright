package domain

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

const (
	// RulePhaseBefore runs before a property transition is committed.
	RulePhaseBefore = "before"
	// RulePhaseAfter runs after a property transition is committed (default).
	RulePhaseAfter = "after"
)

// RuleSpec is the pure value object parsed from a first-class kind="rule" record.
// Every field maps 1:1 to a transparent, editable property on the record.
type RuleSpec struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	Enabled     bool           `json:"enabled"`
	TargetKind  string         `json:"targetKind"`
	TargetID    string         `json:"targetId,omitempty"`
	ProjectID   string         `json:"projectId,omitempty"`
	LaneID      string         `json:"laneId,omitempty"`
	RepoID      string         `json:"repoId,omitempty"`
	TargetTags  []string       `json:"targetTags,omitempty"`
	OneShot     bool           `json:"oneShot,omitempty"`
	Property    string         `json:"property"`
	FromValue   string         `json:"fromValue,omitempty"`
	ToValue     string         `json:"toValue"`
	Phase       string         `json:"phase"`
	Action      string         `json:"action"`
	ActionArgs  map[string]any `json:"actionArgs,omitempty"`
	Priority    int            `json:"priority"`
	StopOnError bool           `json:"stopOnError"`
}

// PropertyTransition describes a single record property change evaluated against rules.
type PropertyTransition struct {
	Kind      string   `json:"kind"`
	ID        string   `json:"id"`
	Title     string   `json:"title,omitempty"`
	Property  string   `json:"property"`
	FromValue string   `json:"fromValue"`
	ToValue   string   `json:"toValue"`
	Phase     string   `json:"phase,omitempty"`
	ProjectID string   `json:"projectId,omitempty"`
	LaneID    string   `json:"laneId,omitempty"`
	RepoID    string   `json:"repoId,omitempty"`
	PaneID    string   `json:"paneId,omitempty"`
	TaskID    string   `json:"taskId,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

// NormalizeRulePhase returns RulePhaseBefore for "before" and RulePhaseAfter otherwise.
func NormalizeRulePhase(phase string) string {
	if strings.EqualFold(strings.TrimSpace(phase), RulePhaseBefore) {
		return RulePhaseBefore
	}
	return RulePhaseAfter
}

// ParseRuleSpec parses a kind="rule" Record into a normalized RuleSpec value object.
// Enabled defaults strictly to false (opt-in) when omitted.
func ParseRuleSpec(rec Record) RuleSpec {
	enabled := false
	if raw, ok := rec.Props["enabled"]; ok && raw != nil {
		enabled = Truthy(raw)
	}
	spec := RuleSpec{
		ID:          rec.ID,
		Title:       rec.Title(),
		Description: strings.TrimSpace(rec.StringProp("description")),
		Enabled:     enabled,
		TargetKind:  strings.TrimSpace(rec.StringProp("targetKind")),
		TargetID:    strings.TrimSpace(rec.StringProp("targetId")),
		ProjectID:   strings.TrimSpace(rec.StringProp("projectId")),
		LaneID:      strings.TrimSpace(rec.StringProp("laneId")),
		RepoID:      strings.TrimSpace(rec.StringProp("repoId")),
		TargetTags:  parseRuleTagList(rec.Props["targetTags"]),
		OneShot:     rec.BoolProp("oneShot"),
		Property:    strings.TrimSpace(rec.StringProp("property")),
		FromValue:   strings.TrimSpace(rec.StringProp("fromValue")),
		ToValue:     strings.TrimSpace(rec.StringProp("toValue")),
		Phase:       NormalizeRulePhase(rec.StringProp("phase")),
		Action:      strings.TrimSpace(rec.StringProp("action")),
		ActionArgs:  parseRuleActionArgs(rec.Props["actionArgs"]),
		Priority:    rec.IntProp("priority"),
		StopOnError: rec.BoolProp("stopOnError"),
	}
	return spec
}

func parseRuleTagList(raw any) []string {
	if raw == nil {
		return nil
	}
	var items []string
	switch t := raw.(type) {
	case []string:
		items = t
	case []any:
		for _, v := range t {
			if s := NormalizeTagName(FormatValue(v)); s != "" {
				items = append(items, s)
			}
		}
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		if strings.HasPrefix(s, "[") {
			var parsed []string
			if err := json.Unmarshal([]byte(s), &parsed); err == nil {
				items = parsed
			}
		}
		if len(items) == 0 {
			for _, part := range strings.Split(s, ",") {
				if norm := NormalizeTagName(part); norm != "" {
					items = append(items, norm)
				}
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		norm := NormalizeTagName(item)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	return out
}

// RuleSpec parses this record as a RuleSpec.
func (r Record) RuleSpec() RuleSpec {
	return ParseRuleSpec(r)
}

func parseRuleActionArgs(raw any) map[string]any {
	if raw == nil {
		return nil
	}
	switch t := raw.(type) {
	case map[string]any:
		return cloneAnyMap(t)
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out
		}
	default:
		b, err := json.Marshal(t)
		if err == nil {
			var out map[string]any
			if err := json.Unmarshal(b, &out); err == nil {
				return out
			}
		}
	}
	return nil
}

// IsRuleMetadataProp reports whether propName is non-destructive execution telemetry
// written on kind="rule" records (which must never re-trigger rules).
func IsRuleMetadataProp(propName string) bool {
	switch strings.TrimSpace(propName) {
	case "lastTriggeredAt", "triggerCount", "lastError":
		return true
	default:
		return false
	}
}

// RuleMatchesPattern checks whether a rule's match criteria match a transition,
// independent of rule.Enabled (used by dry-run inspection as well as live matching).
func RuleMatchesPattern(rule RuleSpec, tr PropertyTransition) bool {
	if strings.TrimSpace(rule.Action) == "" {
		return false
	}
	trKind := strings.TrimSpace(tr.Kind)
	trProp := strings.TrimSpace(tr.Property)
	if trKind == "" || trProp == "" {
		return false
	}
	// Never match rule execution metadata writes.
	if strings.EqualFold(trKind, "rule") && IsRuleMetadataProp(trProp) {
		return false
	}
	// Wildcard targetKind="*" never matches kind="rule" itself to prevent self-loops.
	ruleKind := strings.TrimSpace(rule.TargetKind)
	if ruleKind == "" {
		return false
	}
	if ruleKind == "*" {
		if strings.EqualFold(trKind, "rule") {
			return false
		}
	} else if !strings.EqualFold(ruleKind, trKind) {
		return false
	}

	ruleProp := strings.TrimSpace(rule.Property)
	if ruleProp == "" {
		return false
	}
	if ruleProp != "*" && !strings.EqualFold(ruleProp, trProp) {
		return false
	}

	if strings.TrimSpace(tr.Phase) != "" {
		if NormalizeRulePhase(rule.Phase) != NormalizeRulePhase(tr.Phase) {
			return false
		}
	}

	fromTr := strings.TrimSpace(tr.FromValue)
	toTr := strings.TrimSpace(tr.ToValue)
	// No-op write where value did not change is not a transition.
	if strings.EqualFold(fromTr, toTr) {
		return false
	}

	ruleFrom := strings.TrimSpace(rule.FromValue)
	if ruleFrom != "" && ruleFrom != "*" && !strings.EqualFold(ruleFrom, fromTr) {
		return false
	}

	ruleTo := strings.TrimSpace(rule.ToValue)
	if ruleTo == "" {
		return false
	}
	if ruleTo != "*" && !strings.EqualFold(ruleTo, toTr) {
		return false
	}

	if ruleTargetID := strings.TrimSpace(rule.TargetID); ruleTargetID != "" && ruleTargetID != "*" {
		if !strings.EqualFold(ruleTargetID, strings.TrimSpace(tr.ID)) {
			return false
		}
	}
	if ruleProjectID := strings.TrimSpace(rule.ProjectID); ruleProjectID != "" && ruleProjectID != "*" {
		if !strings.EqualFold(ruleProjectID, strings.TrimSpace(tr.ProjectID)) {
			return false
		}
	}
	if ruleLaneID := strings.TrimSpace(rule.LaneID); ruleLaneID != "" && ruleLaneID != "*" {
		if !strings.EqualFold(ruleLaneID, strings.TrimSpace(tr.LaneID)) {
			return false
		}
	}
	if ruleRepoID := strings.TrimSpace(rule.RepoID); ruleRepoID != "" && ruleRepoID != "*" {
		if !strings.EqualFold(ruleRepoID, strings.TrimSpace(tr.RepoID)) {
			return false
		}
	}
	if len(rule.TargetTags) > 0 {
		have := make(map[string]bool, len(tr.Tags))
		for _, tag := range tr.Tags {
			if norm := NormalizeTagName(tag); norm != "" {
				have[strings.ToLower(norm)] = true
			}
		}
		for _, wantTag := range rule.TargetTags {
			norm := NormalizeTagName(wantTag)
			if norm == "" {
				continue
			}
			if !have[strings.ToLower(norm)] {
				return false
			}
		}
	}

	return true
}

// RuleMatchesTransition reports whether an enabled rule should execute for tr.
func RuleMatchesTransition(rule RuleSpec, tr PropertyTransition) bool {
	if !rule.Enabled {
		return false
	}
	return RuleMatchesPattern(rule, tr)
}

// ExpandRuleArgs returns a deep copy of args with single-pass template expansion
// for $id, $kind, $property, $from, $to, $title, $projectId, $laneId, $repoId,
// $paneId, and $taskId.
// Single-pass replacement guarantees values containing template tokens are never
// double-expanded.
func ExpandRuleArgs(args map[string]any, tr PropertyTransition) map[string]any {
	if len(args) == 0 {
		return map[string]any{}
	}
	replacer := strings.NewReplacer(
		"$projectId", tr.ProjectID,
		"$property", tr.Property,
		"$laneId", tr.LaneID,
		"$repoId", tr.RepoID,
		"$paneId", tr.PaneID,
		"$taskId", tr.TaskID,
		"$title", tr.Title,
		"$kind", tr.Kind,
		"$from", tr.FromValue,
		"$to", tr.ToValue,
		"$id", tr.ID,
	)
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = expandRuleValue(v, replacer)
	}
	return out
}

func expandRuleValue(v any, replacer *strings.Replacer) any {
	switch t := v.(type) {
	case string:
		return replacer.Replace(t)
	case map[string]any:
		cp := make(map[string]any, len(t))
		for k, val := range t {
			cp[k] = expandRuleValue(val, replacer)
		}
		return cp
	case []any:
		cp := make([]any, len(t))
		for i, item := range t {
			cp[i] = expandRuleValue(item, replacer)
		}
		return cp
	case []string:
		cp := make([]string, len(t))
		for i, item := range t {
			cp[i] = replacer.Replace(item)
		}
		return cp
	default:
		return v
	}
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAnyValue(v)
	}
	return dst
}

func cloneAnyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneAnyMap(t)
	case []any:
		cp := make([]any, len(t))
		for i, item := range t {
			cp[i] = cloneAnyValue(item)
		}
		return cp
	case []string:
		return append([]string(nil), t...)
	default:
		return v
	}
}

// SortRuleSpecs orders rules deterministically: highest priority first, then ID ascending.
func SortRuleSpecs(rules []RuleSpec) {
	slices.SortFunc(rules, func(a, b RuleSpec) int {
		if a.Priority != b.Priority {
			return cmp.Compare(b.Priority, a.Priority)
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
