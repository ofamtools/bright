package store

import (
	"testing"

	"bright/internal/domain"
)

func TestSeedCodeFileNounSettingsAndMigration(t *testing.T) {
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Pre-populate legacy code-file documents + prose documents before SeedDefaults.
	taskRec, err := st.Create(ctx, "task", "task-1", map[string]any{"title": "Refactor"})
	if err != nil {
		t.Fatal(err)
	}
	codeDoc, err := st.Create(ctx, "document", "doc-go1", map[string]any{
		"title":   "scroll.go",
		"path":    "internal/app/scroll.go",
		"format":  "go",
		"taskId":  taskRec.ID,
		"starred": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, taskRec.Ref(), "has_artifact", codeDoc.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "doc-md1", map[string]any{
		"title":  "purpose.md",
		"path":   "docs/purpose.md",
		"format": "md",
		"taskId": taskRec.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "doc-authored", map[string]any{
		"title": "main.go",
		"path":  "main.go",
		"body":  "Design commentary",
	}); err != nil {
		t.Fatal(err)
	}

	// Run SeedDefaults twice to verify idempotency.
	for range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatalf("SeedDefaults: %v", err)
		}
	}

	// Noun & settings exist with expected defaults.
	if _, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: domain.CodeFileKind}); err != nil {
		t.Fatalf("noun:code_file missing: %v", err)
	}
	sep, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.CodeFileSeparateNounSetting})
	if err != nil || !sep.BoolProp("value") {
		t.Fatalf("signals.separate_code_files = %+v, err=%v (want true)", sep, err)
	}
	inArt, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.CodeFileInArtifactsSetting})
	if err != nil || inArt.BoolProp("value") {
		t.Fatalf("ui.code_files_in_artifacts = %+v, err=%v (want false)", inArt, err)
	}

	// Legacy scroll.go moved to code_file with language=go, starred preserved, and relation preserved.
	moved, err := st.Get(ctx, domain.Ref{Kind: domain.CodeFileKind, ID: "doc-go1"})
	if err != nil {
		t.Fatalf("code_file:doc-go1 missing: %v", err)
	}
	if moved.StringProp("language") != "go" || !moved.BoolProp("starred") {
		t.Fatalf("moved code_file props = %+v", moved.Props)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "document", ID: "doc-go1"}); err == nil {
		t.Fatalf("old document:doc-go1 still exists after migration")
	}
	rels, err := st.Related(ctx, moved.Ref(), "has_artifact")
	if err != nil || len(rels) != 1 || rels[0].From != taskRec.Ref() {
		t.Fatalf("migrated relations = %+v, err=%v", rels, err)
	}

	// Prose and authored documents remained documents.
	for _, id := range []string{"doc-md1", "doc-authored"} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "document", ID: id}); err != nil {
			t.Errorf("document:%s should remain document: %v", id, err)
		}
	}
}

func TestSeedCodeFilesRespectsOptOut(t *testing.T) {
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.Create(ctx, "setting", domain.CodeFileSeparateNounSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "doc-keep", map[string]any{"title": "main.go", "path": "main.go", "format": "go"}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "document", ID: "doc-keep"}); err != nil {
		t.Fatalf("opt-out document:doc-keep was migrated: %v", err)
	}
}
