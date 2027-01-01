package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedPromptArtifactSettingAndSchemas(t *testing.T) {
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	// 1. Setting signals.pin_prompt_artifacts is seeded with bool metadata.
	setting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "signals.pin_prompt_artifacts"})
	if err != nil {
		t.Fatalf("get signals.pin_prompt_artifacts: %v", err)
	}
	if !setting.BoolProp("value") {
		t.Errorf("signals.pin_prompt_artifacts default value = %v, want true", setting.Props["value"])
	}
	if got := setting.StringProp("valueType"); got != "bool" {
		t.Errorf("signals.pin_prompt_artifacts valueType = %q, want bool", got)
	}
	if got := setting.StringProp("category"); got != "automation" {
		t.Errorf("signals.pin_prompt_artifacts category = %q, want automation", got)
	}

	// 2. Artifact noun schemas expose typed prompt-artifact properties.
	for _, kind := range []string{"document", "link", "pr", "snippet", "service", "question"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatalf("get noun:%s: %v", kind, err)
		}
		sc := rec.NounSchema()
		for _, want := range []struct {
			name   string
			typ    domain.PropertyType
			target string
		}{
			{"starred", domain.PropBool, ""},
			{"pinned", domain.PropBool, ""},
			{"projectId", domain.PropRef, "project"},
			{"fromUserPrompt", domain.PropBool, ""},
			{"captureSource", domain.PropString, ""},
		} {
			ps, ok := sc.PropertySpec(want.name)
			if !ok {
				t.Errorf("noun:%s missing property %q", kind, want.name)
				continue
			}
			if ps.Type != want.typ {
				t.Errorf("noun:%s.%s type = %q, want %q", kind, want.name, ps.Type, want.typ)
			}
			if want.target != "" && ps.TargetKind != want.target {
				t.Errorf("noun:%s.%s targetKind = %q, want %q", kind, want.name, ps.TargetKind, want.target)
			}
		}
	}

	// 3. link has taskId & paneId refs; context has starred.
	linkRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "link"})
	if err != nil {
		t.Fatal(err)
	}
	linkSc := linkRec.NounSchema()
	if ps, ok := linkSc.PropertySpec("taskId"); !ok || ps.Type != domain.PropRef || ps.TargetKind != "task" {
		t.Errorf("noun:link missing ref taskId->task, got ok=%v spec=%+v", ok, ps)
	}
	if ps, ok := linkSc.PropertySpec("paneId"); !ok || ps.Type != domain.PropRef || ps.TargetKind != "pane" {
		t.Errorf("noun:link missing ref paneId->pane, got ok=%v spec=%+v", ok, ps)
	}

	ctxRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "context"})
	if err != nil {
		t.Fatal(err)
	}
	if ps, ok := ctxRec.NounSchema().PropertySpec("starred"); !ok || ps.Type != domain.PropBool {
		t.Errorf("noun:context missing bool starred, got ok=%v spec=%+v", ok, ps)
	}
}

func TestOlderDatabaseMigratesArtifactSchemasAndPreservesSetting(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Simulate an older DB with legacy document/link/context nouns and opted-out setting.
	if _, err := st.Create(ctx, "noun", "document", map[string]any{
		"title": "My Docs",
		"properties": []any{
			map[string]any{"name": "title", "type": "string"},
			map[string]any{"name": "path", "type": "path"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "noun", "link", map[string]any{
		"title": "My Links",
		"properties": []any{
			map[string]any{"name": "title", "type": "string"},
			map[string]any{"name": "url", "type": "url"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "setting", "signals.pin_prompt_artifacts", map[string]any{
		"title": "Custom Title",
		"value": false,
	}); err != nil {
		t.Fatal(err)
	}

	// Idempotent across repeated SeedDefaults runs.
	for range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatalf("SeedDefaults: %v", err)
		}
	}

	docRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "document"})
	if err != nil {
		t.Fatal(err)
	}
	if docRec.Title() != "My Docs" {
		t.Errorf("legacy document noun title overwritten: got %q", docRec.Title())
	}
	docSc := docRec.NounSchema()
	for _, prop := range []string{"title", "path", "starred", "pinned", "projectId", "fromUserPrompt", "captureSource", "contentHash", "reviewStatus"} {
		if _, ok := docSc.PropertySpec(prop); !ok {
			t.Errorf("migrated noun:document missing %q", prop)
		}
	}
	if len(docSc.Properties) != 9 {
		t.Errorf("migrated noun:document duplicate props: len=%d", len(docSc.Properties))
	}

	linkRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "link"})
	if err != nil {
		t.Fatal(err)
	}
	linkSc := linkRec.NounSchema()
	for _, prop := range []string{"starred", "pinned", "projectId", "fromUserPrompt", "captureSource", "taskId", "paneId"} {
		if _, ok := linkSc.PropertySpec(prop); !ok {
			t.Errorf("migrated noun:link missing %q", prop)
		}
	}

	setRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "signals.pin_prompt_artifacts"})
	if err != nil {
		t.Fatal(err)
	}
	if setRec.BoolProp("value") {
		t.Errorf("existing signals.pin_prompt_artifacts=false was overwritten to true")
	}
	if setRec.StringProp("valueType") != "bool" {
		t.Errorf("migrated setting missing valueType=bool, got %q", setRec.StringProp("valueType"))
	}
}
