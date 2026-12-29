package signals

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestIngestHookDocumentArtifactCodeFileDoesNotCreateDuplicateDocument(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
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
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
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

func TestCodeFileCaptureDisabledByDefaultKeepsDocuments(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	// Default (signals.capture_code_files=false): skip source code files in both Scan and IngestHook
	// without downgrading them to document, while continuing to capture Markdown documents.
	ext.Scan(ctx, "pane-default", "task-default", "edited internal/signals/extractor.go and docs/design.md")
	ext.IngestHook(ctx, HookEvent{
		PaneID:       "pane-default",
		TaskID:       "task-default",
		State:        "running",
		TouchedFiles: []string{"internal/app/app.go", "docs/notes.md"},
		Artifacts: []HookArtifact{
			{Kind: "document", Title: "main.go", Path: "cmd/mab/main.go", Format: "go"},
			{Kind: "code_file", Title: "util.ts", Path: "web/util.ts", Format: "ts"},
			{Kind: "document", Title: "plan.md", Path: "docs/plan.md", Format: "md"},
		},
	})

	codeFiles, err := st.List(ctx, domain.Query{Kind: domain.CodeFileKind, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(codeFiles) != 0 {
		t.Fatalf("expected 0 code_file records by default, got %+v", codeFiles)
	}
	docs, err := st.List(ctx, domain.Query{Kind: "document", IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 {
		t.Fatalf("expected 3 markdown document records (no code files downgraded), got %d: %+v", len(docs), docs)
	}
	for _, d := range docs {
		if domain.IsCodeFilePath(d.StringProp("path")) {
			t.Fatalf("code file %q was downgraded to document while signals.capture_code_files=false", d.StringProp("path"))
		}
	}
}
