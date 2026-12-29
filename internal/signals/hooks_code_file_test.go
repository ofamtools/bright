package signals

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestIngestHookDocumentArtifactCodeFileDoesNotCreateDuplicateDocument(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	const path = "internal/domain/schema.go"
	legacyID := shortID("doc", path)
	if _, err := st.Create(ctx, domain.CodeFileKind, legacyID, map[string]any{
		"title":    "schema.go",
		"path":     path,
		"format":   "go",
		"language": "go",
	}); err != nil {
		t.Fatal(err)
	}

	ext.IngestHook(ctx, HookEvent{
		PaneID: "pane-cf",
		TaskID: "task-cf",
		State:  "running",
		Artifacts: []HookArtifact{
			{Kind: "document", Title: "schema.go", Path: path, Format: "go"},
		},
	})

	docs, err := st.List(ctx, domain.Query{Kind: "document", IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("expected 0 document records for code file hook artifact, got %+v", docs)
	}

	codeFiles, err := st.List(ctx, domain.Query{Kind: domain.CodeFileKind, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(codeFiles) != 1 || codeFiles[0].ID != legacyID {
		t.Fatalf("expected single reused code_file:%s, got %+v", legacyID, codeFiles)
	}
}

// A file that was already seen is enriched on its migrated record, also from a pane that has
// no recent capture of it.
func TestIngestHookSeenCodeFileFromAnotherPaneReusesMigratedRecord(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	const path = "internal/domain/schema.go"
	legacyID := shortID("doc", path)
	if _, err := st.Create(ctx, domain.CodeFileKind, legacyID, map[string]any{
		"title": "schema.go",
		"path":  path,
	}); err != nil {
		t.Fatal(err)
	}

	for _, pane := range []string{"pane-one", "pane-two"} {
		ext.IngestHook(ctx, HookEvent{
			PaneID:    pane,
			State:     "running",
			Artifacts: []HookArtifact{{Kind: "document", Title: "schema.go", Path: path, Format: "go"}},
		})
	}

	codeFiles, err := st.List(ctx, domain.Query{Kind: domain.CodeFileKind, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(codeFiles) != 1 || codeFiles[0].ID != legacyID {
		t.Fatalf("expected single reused code_file:%s, got %+v", legacyID, codeFiles)
	}
}
