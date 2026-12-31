package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestNounSchemaMergesBuiltinDefaultsAndPreservesOverrides(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	// Simulate an older DB's noun:task record that has user customizations but is missing
	// newer built-in properties and defaults (minorMode, icon, color, copyProp, etc.).
	legacyTask, err := st.Upsert(ctx, "noun", "task", map[string]any{
		"plural":      "My Tasks",
		"icon":        "",
		"color":       "",
		"minorMode":   "",
		"labelProp":   "",
		"copyProp":    "",
		"showView":    "",
		"views":       map[string]any{"show": "custom.task.show"},
		"description": "",
		"properties": []any{
			map[string]any{"name": "title", "type": "string"},
			map[string]any{
				"name":        "status",
				"type":        "enum",
				"options":     []any{"backlog", "active", "shipped"},
				"description": "Owner custom workflow",
			},
			map[string]any{"name": "sprint", "type": "string"},
		},
	})
	if err != nil {
		t.Fatalf("upsert legacy noun:task: %v", err)
	}

	merged := st.NounSchema(ctx, legacyTask)
	base, ok := BuiltinNounSchema("task")
	if !ok {
		t.Fatal("expected built-in schema for task")
	}

	// Persisted overrides MUST win.
	if merged.Plural != "My Tasks" {
		t.Errorf("Plural = %q, want persisted override %q", merged.Plural, "My Tasks")
	}
	if merged.Views["show"] != "custom.task.show" || merged.ShowView != "custom.task.show" {
		t.Errorf("Views/ShowView = %v / %q, want custom.task.show", merged.Views, merged.ShowView)
	}
	if stSpec, ok := merged.PropertySpec("status"); !ok {
		t.Fatal("missing status property")
	} else {
		if !slices.Equal(stSpec.Options, []string{"backlog", "active", "shipped"}) {
			t.Errorf("status.Options = %v, want user override", stSpec.Options)
		}
		if stSpec.Description != "Owner custom workflow" {
			t.Errorf("status.Description = %q, want user override", stSpec.Description)
		}
	}
	if _, ok := merged.PropertySpec("sprint"); !ok {
		t.Error("missing user custom property sprint")
	}

	// Missing built-in defaults and properties MUST fill in seamlessly.
	if merged.Icon != base.Icon {
		t.Errorf("Icon = %q, want built-in %q", merged.Icon, base.Icon)
	}
	if merged.Color != base.Color {
		t.Errorf("Color = %q, want built-in %q", merged.Color, base.Color)
	}
	if merged.MinorMode != base.MinorMode {
		t.Errorf("MinorMode = %q, want built-in %q", merged.MinorMode, base.MinorMode)
	}
	for _, wantProp := range []string{"parentId", "projectId", "notes", "todayDate"} {
		if _, has := merged.PropertySpec(wantProp); !has {
			t.Errorf("expected missing built-in property %q to be merged into task schema", wantProp)
		}
	}

	// Absent/nil `also` inherits built-in defaults, while explicit empty `[]` stays empty.
	docRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "document"})
	if err != nil {
		t.Fatalf("get noun:document: %v", err)
	}
	docNilAlso := docRec.Clone()
	delete(docNilAlso.Props, "also")
	if got := st.NounSchema(ctx, docNilAlso).Also; !slices.Equal(got, []string{"file"}) {
		t.Errorf("document with absent also got %v, want [file]", got)
	}
	docEmptyAlso := docRec.Clone()
	docEmptyAlso.Props["also"] = []any{}
	if got := st.NounSchema(ctx, docEmptyAlso).Also; len(got) != 0 {
		t.Errorf("document with explicit empty also got %v, want empty", got)
	}

	// Mutating a returned BuiltinNounSchema copy must not affect future lookups.
	copyA, _ := BuiltinNounSchema("task")
	copyA.Properties[0].Name = "mutated"
	copyB, _ := BuiltinNounSchema("task")
	if copyB.Properties[0].Name == "mutated" {
		t.Fatal("BuiltinNounSchema returned shared mutable Properties slice")
	}
}
