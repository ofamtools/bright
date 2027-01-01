package domain

import (
	"strings"
	"testing"

	"ofam.dev/o-tui/codeform"
)

func testCodedForms() []codeform.Spec {
	return []codeform.Spec{
		{
			ID:        "form-model",
			Title:     "Model & Harness Config",
			Triggers:  []string{"config", "cfg", "edit", "model", "c"},
			AutoInfer: true,
			Facets: []codeform.Facet{
				{ID: "harness", Label: "Harness", Order: 1},
				{ID: "model", Label: "Model", Order: 2},
				{ID: "effort", Label: "Effort", Order: 3},
				{ID: "fast", Label: "Speed", Order: 4},
			},
			Options: []codeform.Option{
				{Code: "x", Facet: "harness", Value: "codex", Label: "Codex"},
				{Code: "c", Facet: "harness", Value: "claude", Label: "Claude"},
				{Code: "a", Facet: "harness", Value: "antigravity", Label: "Antigravity"},
				{Code: "n", Facet: "model", Value: "neon", Label: "Neon", Requires: map[string][]string{"harness": {"antigravity"}}},
				{Code: "o", Facet: "model", Value: "opus", Label: "Opus", Requires: map[string][]string{"harness": {"claude"}}},
				{Code: "h", Facet: "effort", Value: "high", Label: "High"},
				{Code: "m", Facet: "effort", Value: "medium", Label: "Mid"},
				{Code: "l", Facet: "effort", Value: "low", Label: "Low"},
				{Code: "f", Facet: "fast", Value: "true", Label: "Fast"},
				{Code: "F", Facet: "fast", Value: "false", Label: "Not-fast"},
			},
		},
		{
			ID:        "form-task",
			Title:     "Quick Task Options",
			Triggers:  []string{"taskcfg", "task", "t"},
			AutoInfer: true,
			Facets: []codeform.Facet{
				{ID: "priority", Label: "Priority", Order: 1},
				{ID: "queue", Label: "Queue", Order: 2},
			},
			Options: []codeform.Option{
				{Code: "u", Facet: "priority", Value: "p0", Label: "P0 Urgent"},
				{Code: "h", Facet: "priority", Value: "p1", Label: "P1 High"},
				{Code: "r", Facet: "queue", Value: "queue:ready", Label: "Ready"},
			},
		},
	}
}

func TestParseOmniPromptWithFormsInteractiveAndInline(t *testing.T) {
	forms := testCodedForms()
	w := codeform.DefaultMatchWeights()

	// 1. #config and #edit act as aliases that activate OmniRouteCodedForm.
	for _, perm := range []string{"#config hna", "#config nha", "#config ahn"} {
		r := ParseOmniPromptWithForms(perm, nil, nil, nil, forms, w)
		if r.Kind != OmniRouteCodedForm || r.CodedFormID != "form-model" || r.CodedFormEdit {
			t.Fatalf("%q -> %+v", perm, r)
		}
		if r.CodedValues["harness"].Value != "antigravity" || r.CodedValues["model"].Value != "neon" || r.CodedValues["effort"].Value != "high" {
			t.Fatalf("%q values = %+v", perm, r.CodedValues)
		}
	}

	re := ParseOmniPromptWithForms("#edit nh", nil, nil, nil, forms, w)
	if re.Kind != OmniRouteCodedForm || !re.CodedFormEdit || re.CodedValues["harness"].Value != "antigravity" || !re.CodedValues["harness"].Inferred {
		t.Fatalf("#edit nh -> %+v", re)
	}

	// 2. Inline #c:hna, exact #cfg:fhn, fuzzy #cnfg:fhn, and transposition-typo #ocnf:nhf inside regular prompts & #ask tags.
	for _, prompt := range []string{
		"#ask #c:nhf Why did CI fail?",
		"#ask #ocnf:nhf Why did CI fail?",
		"#ask #cnfg:fhn Why did CI fail?",
		"#ask #cfg:fhn Why did CI fail?",
	} {
		r := ParseOmniPromptWithForms(prompt, nil, nil, nil, forms, w)
		if r.Kind != OmniRouteTagMake || r.TargetKind != "question" {
			t.Fatalf("%q -> kind=%s target=%s", prompt, r.Kind, r.TargetKind)
		}
		if r.CleanText != "Why did CI fail?" {
			t.Fatalf("%q CleanText = %q", prompt, r.CleanText)
		}
		if r.CodedFormID != "form-model" || r.CodedValues["harness"].Value != "antigravity" || r.CodedValues["model"].Value != "neon" || r.CodedValues["effort"].Value != "high" || r.CodedValues["fast"].Value != "true" {
			t.Fatalf("%q CodedValues = %+v", prompt, r.CodedValues)
		}
	}

	// 3. Ambiguous inline selector surfaces ambiguity without silently guessing.
	ambForms := []codeform.Spec{
		{ID: "form-model", Title: "Model", Triggers: []string{"model"}},
		{ID: "form-mode", Title: "Mode", Triggers: []string{"mode"}},
	}
	ra := ParseOmniPromptWithForms("#mo:hna fix it", nil, nil, nil, ambForms, w)
	if len(ra.CodedAmbiguous) != 2 || !strings.Contains(ra.SummaryBadge, "Ambiguous") {
		t.Fatalf("expected ambiguity notice, got %+v", ra)
	}
}

func TestCodedFormRecordRoundTrip(t *testing.T) {
	spec := testCodedForms()[0]
	spec.Prefixes = []rune{'g'}
	props := CodedFormRecordProps(spec)
	props["title"] = spec.Title
	props["triggers"] = []any{"config", "edit"}
	props["autoInfer"] = true
	rec := Record{Kind: CodedFormKind, ID: spec.ID, Props: props}
	got := CodedFormSpec(rec, true)
	if got.ID != spec.ID || len(got.Prefixes) != 1 || got.Prefixes[0] != 'g' || len(got.Options) != len(spec.Options) {
		t.Fatalf("round-trip spec mismatch: %+v", got)
	}
	// Global opt-out overrides AutoInfer to false.
	gotOff := CodedFormSpec(rec, false)
	if gotOff.AutoInfer {
		t.Fatalf("expected global AutoInfer=false to override")
	}
}
