package pipeline

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
)

// ComposerChoice is a picker-ready option for building steps in pipelines or composed verbs.
type ComposerChoice struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // record, shell, gate, agent
	Label       string   `json:"label"`
	Badge       string   `json:"badge"`
	Detail      string   `json:"detail"`
	Color       string   `json:"color"`
	ActionID    string   `json:"actionId,omitempty"`
	ParamNames  []string `json:"paramNames,omitempty"`
	SuggestedID string   `json:"suggestedId,omitempty"`
}

// VarSuggestion describes one typed $-variable completion for step argument authoring.
type VarSuggestion struct {
	Expr        string `json:"expr"`
	Root        string `json:"root"`
	Description string `json:"description"`
	ExampleType string `json:"exampleType"`
}

// ValidationIssue describes a static problem found in a step sequence before execution.
type ValidationIssue struct {
	StepIndex int    `json:"stepIndex"`
	StepID    string `json:"stepId,omitempty"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// ComposerStepKinds returns the canonical picker options for selecting a step kind.
func ComposerStepKinds() []ComposerChoice {
	return []ComposerChoice{
		{ID: "record", Kind: "record", Label: "Catalog Action / Verb", Badge: "record", Detail: "Invoke any atomic action or composed verb with typed $args/$task/$last/$record/$focus", Color: "cyan"},
		{ID: "shell", Kind: "shell", Label: "Shell Command", Badge: "shell", Detail: "Run a deterministic shell command in cwd with $task/$last/$args expansion", Color: "emerald"},
		{ID: "gate", Kind: "gate", Label: "Gate / Approval", Badge: "gate", Detail: "Assert substring in $last output or wait for APPROVE in interactive pipelines", Color: "amber"},
		{ID: "agent", Kind: "agent", Label: "Agent Stage", Badge: "agent", Detail: "Spawn a managed AI harness pane with task manifest & step completion signal", Color: "violet"},
	}
}

// ComposerActionChoices projects ActionSpecs into deterministic picker choices for the Step Composer.
func ComposerActionChoices(specs []catalog.ActionSpec) []ComposerChoice {
	out := make([]ComposerChoice, 0, len(specs))
	for _, sp := range specs {
		names := make([]string, 0, len(sp.Params))
		for _, p := range sp.Params {
			names = append(names, p.Name)
		}
		detail := cmp.Or(sp.Description, sp.ID)
		if len(names) > 0 {
			detail = fmt.Sprintf("%s · params: %s", detail, strings.Join(names, ", "))
		}
		col := "cyan"
		switch sp.Tier {
		case "high":
			col = "magenta"
		case "mid":
			col = "blue"
		}
		out = append(out, ComposerChoice{
			ID:          sp.ID,
			Kind:        "record",
			Label:       cmp.Or(sp.Title, sp.ID),
			Badge:       cmp.Or(sp.Tier, "action"),
			Detail:      detail,
			Color:       col,
			ActionID:    sp.ID,
			ParamNames:  names,
			SuggestedID: slugify(sp.ID),
		})
	}
	return out
}

// SuggestActionArgs builds starter typed $-variable argument mappings for an ActionSpec
// so a picker-composed step works immediately with sensible defaults.
func SuggestActionArgs(spec catalog.ActionSpec) map[string]any {
	out := map[string]any{}
	for _, p := range spec.Params {
		if p.Default != nil {
			out[p.Name] = p.Default
			continue
		}
		if !p.Required {
			continue
		}
		switch {
		case p.Name == "taskId" || (p.Name == "id" && p.TargetKind == "task"):
			out[p.Name] = "$task.id"
		case p.Name == "id" && p.TargetKind != "":
			out[p.Name] = "$record.id"
		case p.Name == "kind":
			out[p.Name] = "$record.kind"
		default:
			out[p.Name] = "$args." + p.Name
		}
	}
	return out
}

// BuildActionStep constructs a StepSpec invoking spec with optional arg overrides
// merged onto SuggestActionArgs(spec).
func BuildActionStep(spec catalog.ActionSpec, argOverrides map[string]any) StepSpec {
	args := SuggestActionArgs(spec)
	for k, v := range argOverrides {
		args[k] = v
	}
	if len(args) == 0 {
		args = nil
	}
	return StepSpec{
		ID:     "step-" + slugify(spec.ID),
		Name:   cmp.Or(spec.Title, spec.ID),
		Kind:   "record",
		Action: spec.ID,
		Args:   args,
	}
}

// BuildShellStep constructs a deterministic shell StepSpec.
func BuildShellStep(name, command string) StepSpec {
	title := cmp.Or(strings.TrimSpace(name), "Shell command")
	return StepSpec{
		ID:      "step-" + slugify(title),
		Name:    title,
		Kind:    "shell",
		Command: command,
	}
}

// BuildGateStep constructs a gate StepSpec (expect="APPROVE" for interactive QA gate).
func BuildGateStep(name, expect, prompt string) StepSpec {
	title := cmp.Or(strings.TrimSpace(name), "Gate")
	return StepSpec{
		ID:     "step-" + slugify(title),
		Name:   title,
		Kind:   "gate",
		Expect: expect,
		Prompt: prompt,
	}
}

// BuildAgentStep constructs an AI agent stage StepSpec.
func BuildAgentStep(name, harness, prompt string) StepSpec {
	title := cmp.Or(strings.TrimSpace(name), "Agent stage")
	return StepSpec{
		ID:      "step-" + slugify(title),
		Name:    title,
		Kind:    "agent",
		Harness: harness,
		Prompt:  prompt,
	}
}

// VariableSuggestions returns standard typed $-variable completions, optionally filtered by root names.
func VariableSuggestions(roots ...string) []VarSuggestion {
	all := []VarSuggestion{
		{Expr: "$args.id", Root: "args", Description: "Target ID passed by caller", ExampleType: "string"},
		{Expr: "$args.title", Root: "args", Description: "Title argument passed by caller", ExampleType: "string"},
		{Expr: "$task.id", Root: "task", Description: "Bound task ID", ExampleType: "string"},
		{Expr: "$task.title", Root: "task", Description: "Bound task title", ExampleType: "string"},
		{Expr: "$task.status", Root: "task", Description: "Bound task status", ExampleType: "string"},
		{Expr: "$task.cwd", Root: "task", Description: "Bound task working directory", ExampleType: "string"},
		{Expr: "$last", Root: "last", Description: "Typed value returned by previous step", ExampleType: "any"},
		{Expr: "$last.id", Root: "last", Description: "Record ID returned by previous step", ExampleType: "string"},
		{Expr: "$last.output", Root: "last", Description: "Text output of previous step", ExampleType: "string"},
		{Expr: "$record.id", Root: "record", Description: "Target record ID", ExampleType: "string"},
		{Expr: "$record.kind", Root: "record", Description: "Target record noun kind", ExampleType: "string"},
		{Expr: "$record.title", Root: "record", Description: "Target record title", ExampleType: "string"},
		{Expr: "$focus.id", Root: "focus", Description: "Currently focused record ID", ExampleType: "string"},
		{Expr: "$focus.kind", Root: "focus", Description: "Currently focused record kind", ExampleType: "string"},
		{Expr: "$focus.title", Root: "focus", Description: "Currently focused record title", ExampleType: "string"},
	}
	if len(roots) == 0 {
		return all
	}
	want := make(map[string]bool, len(roots))
	for _, r := range roots {
		want[strings.TrimPrefix(strings.ToLower(strings.TrimSpace(r)), "$")] = true
	}
	var filtered []VarSuggestion
	for _, s := range all {
		if want[s.Root] {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

// AppendStep returns a new slice with step appended and assigned a unique ID.
func AppendStep(steps []StepSpec, step StepSpec) []StepSpec {
	out := slices.Clone(steps)
	step = ensureUniqueStepID(out, step)
	return append(out, step)
}

// InsertStep returns a new slice with step inserted at index (clamped to valid bounds).
func InsertStep(steps []StepSpec, index int, step StepSpec) []StepSpec {
	out := slices.Clone(steps)
	step = ensureUniqueStepID(out, step)
	if index < 0 {
		index = 0
	}
	if index > len(out) {
		index = len(out)
	}
	return slices.Insert(out, index, step)
}

// MoveStep returns a new slice with the step at from moved to to.
func MoveStep(steps []StepSpec, from, to int) []StepSpec {
	if from < 0 || from >= len(steps) || to < 0 || to >= len(steps) || from == to {
		return slices.Clone(steps)
	}
	out := slices.Clone(steps)
	item := out[from]
	out = slices.Delete(out, from, from+1)
	return slices.Insert(out, to, item)
}

// RemoveStep returns a new slice without the step at index.
func RemoveStep(steps []StepSpec, index int) []StepSpec {
	if index < 0 || index >= len(steps) {
		return slices.Clone(steps)
	}
	out := slices.Clone(steps)
	return slices.Delete(out, index, index+1)
}

// ValidateSteps checks a slice of StepSpecs for structural authoring errors.
func ValidateSteps(steps []StepSpec) []ValidationIssue {
	return ValidateVerbSteps("", steps)
}

// ValidateVerbSteps validates steps and additionally flags direct self-recursion when
// actionID matches a step's action target.
func ValidateVerbSteps(actionID string, steps []StepSpec) []ValidationIssue {
	var issues []ValidationIssue
	if len(steps) == 0 {
		issues = append(issues, ValidationIssue{
			StepIndex: -1,
			Code:      "empty_steps",
			Message:   "at least one step is required",
		})
		return issues
	}
	seenIDs := map[string]bool{}
	for i, raw := range steps {
		st := normalizeStepSpec(raw, i)
		if raw.ID != "" {
			if seenIDs[raw.ID] {
				issues = append(issues, ValidationIssue{
					StepIndex: i,
					StepID:    raw.ID,
					Code:      "duplicate_step_id",
					Message:   fmt.Sprintf("duplicate step id %q", raw.ID),
				})
			}
			seenIDs[raw.ID] = true
		}
		switch strings.ToLower(st.Kind) {
		case "record", "action", "verb":
			if strings.TrimSpace(st.Action) == "" {
				issues = append(issues, ValidationIssue{
					StepIndex: i,
					StepID:    st.ID,
					Code:      "missing_action",
					Message:   "record step requires an action id",
				})
			} else if actionID != "" && st.Action == actionID {
				issues = append(issues, ValidationIssue{
					StepIndex: i,
					StepID:    st.ID,
					Code:      "self_cycle",
					Message:   fmt.Sprintf("step directly invokes its own verb %q (cycle)", actionID),
				})
			}
		case "shell":
			if strings.TrimSpace(st.Command) == "" {
				issues = append(issues, ValidationIssue{
					StepIndex: i,
					StepID:    st.ID,
					Code:      "missing_command",
					Message:   "shell step requires a command",
				})
			}
		case "gate", "agent":
			// Valid with empty expect (APPROVE gate) or prompt.
		default:
			issues = append(issues, ValidationIssue{
				StepIndex: i,
				StepID:    st.ID,
				Code:      "unknown_kind",
				Message:   fmt.Sprintf("unknown step kind %q", st.Kind),
			})
		}
	}
	return issues
}

// FormatStepSummary renders a concise single-line summary for picker rows or Inspector previews.
func FormatStepSummary(step StepSpec) string {
	st := normalizeStepSpec(step, 0)
	switch strings.ToLower(st.Kind) {
	case "record", "action", "verb":
		if len(st.Args) == 0 {
			return fmt.Sprintf("record · %s", st.Action)
		}
		keys := make([]string, 0, len(st.Args))
		for k := range st.Args {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%v", k, st.Args[k]))
		}
		return fmt.Sprintf("record · %s (%s)", st.Action, strings.Join(parts, ", "))
	case "shell":
		return fmt.Sprintf("shell · %s", strings.TrimSpace(st.Command))
	case "gate":
		want := cmp.Or(strings.TrimSpace(st.Expect), "APPROVE")
		return fmt.Sprintf("gate · %s", want)
	case "agent":
		h := cmp.Or(strings.TrimSpace(st.Harness), "default")
		return fmt.Sprintf("agent[%s] · %s", h, firstLineCompact(st.Prompt, 60))
	default:
		return fmt.Sprintf("%s · %s", st.Kind, st.Name)
	}
}

// StepsToProp converts typed StepSpecs into JSON-friendly []map[string]any for record storage.
func StepsToProp(steps []StepSpec) []map[string]any {
	if len(steps) == 0 {
		return nil
	}
	b, err := json.Marshal(steps)
	if err != nil {
		return nil
	}
	var out []map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func ensureUniqueStepID(existing []StepSpec, step StepSpec) StepSpec {
	base := strings.TrimSpace(step.ID)
	if base == "" {
		base = fmt.Sprintf("step-%d", len(existing)+1)
	}
	taken := make(map[string]bool, len(existing))
	for _, s := range existing {
		taken[s.ID] = true
	}
	if !taken[base] {
		step.ID = base
		return step
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if !taken[cand] {
			step.ID = cand
			return step
		}
	}
}
