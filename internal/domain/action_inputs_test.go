package domain_test

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestActionInputsClassificationAndMissing(t *testing.T) {
	spec := catalog.ActionSpec{
		ID:    "demo.run",
		Title: "Demo Action",
		Params: []catalog.ParamSpec{
			{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "Noun kind"},
			{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true, Description: "Target record"},
			{Name: "mode", Type: "string", Enum: []string{"fast", "safe"}, Required: true, Default: "fast"},
			{Name: "dryRun", Type: "bool", Required: true},
			{Name: "title", Type: "string", Required: true, Description: "Display title"},
			{Name: "optionalNote", Type: "string", Required: false},
		},
	}

	// All 5 required params missing initially; optional param excluded.
	missing := domain.MissingRequiredInputs(spec, nil)
	if len(missing) != 5 {
		t.Fatalf("len(missing) = %d, want 5: %+v", len(missing), missing)
	}

	wantKinds := []struct {
		name       string
		promptKind string
		targetKind string
	}{
		{"kind", domain.InputPromptRefPicker, "noun"},
		{"id", domain.InputPromptRefPicker, ""},
		{"mode", domain.InputPromptEnumPicker, ""},
		{"dryRun", domain.InputPromptBoolPicker, ""},
		{"title", domain.InputPromptTextInput, ""},
	}
	for i, w := range wantKinds {
		got := missing[i]
		if got.Name != w.name || got.PromptKind != w.promptKind || got.TargetKind != w.targetKind {
			t.Errorf("missing[%d] = {Name:%q PromptKind:%q TargetKind:%q}, want %+v",
				i, got.Name, got.PromptKind, got.TargetKind, w)
		}
	}

	// Providing `kind` resolves TargetKindFrom on `id`; providing `dryRun: false` satisfies bool input.
	partial := map[string]any{
		"kind":   "task",
		"dryRun": false,
		"title":  "   ", // whitespace-only still counts as missing
	}
	missing2 := domain.MissingRequiredInputs(spec, partial)
	if len(missing2) != 3 {
		t.Fatalf("len(missing2) = %d, want 3 (id, mode, title): %+v", len(missing2), missing2)
	}
	if missing2[0].Name != "id" || missing2[0].TargetKind != "task" || missing2[0].PromptKind != domain.InputPromptRefPicker {
		t.Fatalf("dynamic targetKindFrom did not resolve: %+v", missing2[0])
	}
	if missing2[1].Name != "mode" || missing2[1].PromptKind != domain.InputPromptEnumPicker || len(missing2[1].Options) != 2 {
		t.Fatalf("enum prompt mismatch: %+v", missing2[1])
	}
	if missing2[2].Name != "title" || missing2[2].PromptKind != domain.InputPromptTextInput {
		t.Fatalf("whitespace title should remain missing: %+v", missing2[2])
	}

	// All required params filled -> empty slice.
	complete := map[string]any{
		"kind":   "task",
		"id":     "task-1",
		"mode":   "safe",
		"dryRun": false,
		"title":  "Ship it",
	}
	if got := domain.MissingRequiredInputs(spec, complete); len(got) != 0 {
		t.Fatalf("expected 0 missing when complete, got %+v", got)
	}
}

func TestActionInputsDeclarativeInputsAndCatalogSpecs(t *testing.T) {
	cat := catalog.NewDefault()

	renameSpec, ok := cat.Get("record.rename")
	if !ok {
		t.Fatal("record.rename not registered in default catalog")
	}
	renameMissing := domain.MissingRequiredInputs(renameSpec, map[string]any{"kind": "task"})
	if len(renameMissing) != 2 {
		t.Fatalf("record.rename missing = %+v, want 2 (id, newId)", renameMissing)
	}
	if renameMissing[0].Name != "id" || renameMissing[0].PromptKind != domain.InputPromptRefPicker || renameMissing[0].TargetKind != "task" {
		t.Fatalf("record.rename id prompt = %+v", renameMissing[0])
	}
	if renameMissing[1].Name != "newId" || renameMissing[1].PromptKind != domain.InputPromptTextInput {
		t.Fatalf("record.rename newId prompt = %+v", renameMissing[1])
	}

	shellSpec, ok := cat.Get("shell.run")
	if !ok {
		t.Fatal("shell.run not registered in default catalog")
	}
	shellMissing := domain.MissingRequiredInputs(shellSpec, map[string]any{
		"inputs": []map[string]any{
			{
				"name":    "outputMode",
				"label":   "Output Mode",
				"type":    "string",
				"options": []string{"interactive", "temp_artifact", "prompt_save"},
			},
			{
				"name":     "confirmSave",
				"type":     "bool",
				"required": true,
			},
			{
				"name":     "skipMe",
				"type":     "string",
				"required": false,
			},
		},
	})
	if len(shellMissing) != 3 {
		t.Fatalf("shell.run + declarative inputs missing = %+v, want 3 (command, outputMode, confirmSave)", shellMissing)
	}
	if shellMissing[0].Name != "command" || shellMissing[0].PromptKind != domain.InputPromptTextInput {
		t.Fatalf("shellMissing[0] = %+v", shellMissing[0])
	}
	if shellMissing[1].Name != "outputMode" || shellMissing[1].PromptKind != domain.InputPromptEnumPicker || len(shellMissing[1].Options) != 3 {
		t.Fatalf("shellMissing[1] = %+v", shellMissing[1])
	}
	if shellMissing[2].Name != "confirmSave" || shellMissing[2].PromptKind != domain.InputPromptBoolPicker {
		t.Fatalf("shellMissing[2] = %+v", shellMissing[2])
	}
}
