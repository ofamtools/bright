package store

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedCodeFileNounSettingsAndMigration(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestSeedCodeFilesMergesActiveDuplicateAndPreservesRelations(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	task1, err := st.Create(ctx, "task", "task-1", map[string]any{"title": "Primary"})
	if err != nil {
		t.Fatal(err)
	}
	task2, err := st.Create(ctx, "task", "task-2", map[string]any{"title": "Secondary"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Mabuchii"})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-existing code_file lacking several metadata fields that live on the duplicate document.
	existing, err := st.Create(ctx, domain.CodeFileKind, "doc-0c9147a2", map[string]any{
		"title":  "schema.go",
		"path":   "internal/domain/schema.go",
		"format": "go",
		"taskId": task1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, task1.Ref(), "has_artifact", existing.Ref(), nil); err != nil {
		t.Fatal(err)
	}

	// Active duplicate document with normalized-equivalent path, richer metadata, and extra relations.
	dupDoc, err := st.Create(ctx, "document", "doc-0c9147a2", map[string]any{
		"title":          "schema.go",
		"path":           "./internal/domain/schema.go",
		"format":         "go",
		"starred":        true,
		"pinned":         true,
		"fromUserPrompt": true,
		"taskId":         task2.ID, // must NOT overwrite existing task1.ID
		"paneId":         "pane-9",
		"projectId":      proj.ID,
		"tags":           []string{"document", "core"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Duplicate edge (already exists on code_file), new incoming edge, new outgoing edge, and cross-link (would become self-loop).
	if _, err := st.Relate(ctx, task1.Ref(), "has_artifact", dupDoc.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, task2.Ref(), "has_artifact", dupDoc.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, dupDoc.Ref(), "in_project", proj.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, dupDoc.Ref(), "relates_to", existing.Ref(), nil); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatalf("SeedDefaults failed on active duplicate: %v", err)
		}
	}

	// Duplicate document must be deleted.
	if _, err := st.Get(ctx, dupDoc.Ref()); err == nil {
		t.Fatalf("duplicate document:%s still exists after SeedDefaults", dupDoc.ID)
	}

	// Existing code_file must retain its own taskId while gaining missing metadata.
	merged, err := st.Get(ctx, existing.Ref())
	if err != nil {
		t.Fatalf("code_file:%s missing: %v", existing.ID, err)
	}
	if merged.StringProp("taskId") != task1.ID {
		t.Errorf("taskId = %q, want preserved %q", merged.StringProp("taskId"), task1.ID)
	}
	if !merged.BoolProp("starred") || !merged.BoolProp("pinned") || !merged.BoolProp("fromUserPrompt") {
		t.Errorf("expected starred/pinned/fromUserPrompt merged, got %+v", merged.Props)
	}
	if merged.StringProp("language") != "go" || merged.StringProp("paneId") != "pane-9" || merged.StringProp("projectId") != proj.ID {
		t.Errorf("expected language/paneId/projectId merged, got %+v", merged.Props)
	}
	if !slices.Contains(merged.Tags(), "core") || slices.Contains(merged.Tags(), "document") {
		t.Errorf("merged tags = %v, want to include 'core' and exclude 'document'", merged.Tags())
	}

	// Relations migrated without self-loops or duplicate auto-prop taskId edges.
	rels, err := st.Related(ctx, existing.Ref(), "")
	if err != nil {
		t.Fatal(err)
	}
	hasTask1Art, hasTask2Art, hasProj := false, false, false
	for _, r := range rels {
		if r.From == r.To {
			t.Errorf("unexpected self-loop relation after merge: %+v", r)
		}
		if r.Edge == "taskId" && r.From == existing.Ref() && r.To == task2.Ref() {
			t.Errorf("stale auto-prop taskId relation to task-2 leaked onto merged record: %+v", r)
		}
		if r.Edge == "has_artifact" && r.From == task1.Ref() && r.To == existing.Ref() {
			hasTask1Art = true
		}
		if r.Edge == "has_artifact" && r.From == task2.Ref() && r.To == existing.Ref() {
			hasTask2Art = true
		}
		if r.Edge == "in_project" && r.From == existing.Ref() && r.To == proj.Ref() {
			hasProj = true
		}
	}
	if !hasTask1Art || !hasTask2Art || !hasProj {
		t.Errorf("missing migrated relations (task1=%v task2=%v proj=%v); all=%+v", hasTask1Art, hasTask2Art, hasProj, rels)
	}
}

func TestSeedCodeFilesCleansUpArchivedDuplicate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	existing, err := st.Create(ctx, domain.CodeFileKind, "doc-arch", map[string]any{
		"title":  "server.go",
		"path":   "internal/daemon/server.go",
		"format": "go",
	})
	if err != nil {
		t.Fatal(err)
	}
	dupDoc, err := st.Create(ctx, "document", "doc-arch", map[string]any{
		"title":   "server.go",
		"path":    "internal/daemon/server.go",
		"format":  "go",
		"starred": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Archive(ctx, dupDoc.Ref()); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults failed on archived duplicate: %v", err)
	}

	if _, err := st.Get(ctx, dupDoc.Ref()); err == nil {
		t.Fatalf("archived duplicate document:%s still exists after SeedDefaults", dupDoc.ID)
	}
	kept, err := st.Get(ctx, existing.Ref())
	if err != nil {
		t.Fatalf("code_file:%s missing: %v", existing.ID, err)
	}
	if kept.BoolProp("archived") {
		t.Errorf("existing active code_file should remain active, not archived")
	}
	if !kept.BoolProp("starred") {
		t.Errorf("expected starred metadata merged from archived duplicate")
	}
}

func TestSeedCodeFilesRelocatesDifferentPathHashCollision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	task1, err := st.Create(ctx, "task", "task-a", map[string]any{"title": "Task A"})
	if err != nil {
		t.Fatal(err)
	}
	task2, err := st.Create(ctx, "task", "task-b", map[string]any{"title": "Task B"})
	if err != nil {
		t.Fatal(err)
	}

	existing, err := st.Create(ctx, domain.CodeFileKind, "doc-collide", map[string]any{
		"title":  "alpha.go",
		"path":   "internal/a/alpha.go",
		"format": "go",
		"taskId": task1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	colliding, err := st.Create(ctx, "document", "doc-collide", map[string]any{
		"title":  "beta.go",
		"path":   "internal/b/beta.go",
		"format": "go",
		"taskId": task2.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, task2.Ref(), "has_artifact", colliding.Ref(), nil); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatalf("SeedDefaults failed on hash collision: %v", err)
		}
	}

	if _, err := st.Get(ctx, colliding.Ref()); err == nil {
		t.Fatalf("colliding document:%s still exists after relocation", colliding.ID)
	}

	orig, err := st.Get(ctx, existing.Ref())
	if err != nil || orig.StringProp("path") != "internal/a/alpha.go" || orig.StringProp("taskId") != task1.ID {
		t.Fatalf("existing code_file altered on collision: rec=%+v err=%v", orig, err)
	}

	relocated, err := st.Get(ctx, domain.Ref{Kind: domain.CodeFileKind, ID: "doc-collide-2"})
	if err != nil {
		t.Fatalf("relocated code_file:doc-collide-2 missing: %v", err)
	}
	if relocated.StringProp("path") != "internal/b/beta.go" || relocated.StringProp("language") != "go" || relocated.StringProp("taskId") != task2.ID {
		t.Fatalf("relocated code_file props = %+v", relocated.Props)
	}
	rels, err := st.Related(ctx, relocated.Ref(), "has_artifact")
	if err != nil || len(rels) != 1 || rels[0].From != task2.Ref() {
		t.Fatalf("relocated relations = %+v, err=%v", rels, err)
	}
}

func TestSeedCodeFilesRelocatesArchivedDifferentPathCollision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	existing, err := st.Create(ctx, domain.CodeFileKind, "doc-collide", map[string]any{
		"title": "alpha.go",
		"path":  "internal/a/alpha.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := st.Create(ctx, "document", "doc-collide", map[string]any{
		"title":   "beta.go",
		"path":    "internal/b/beta.go",
		"format":  "go",
		"starred": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Archive(ctx, doc.Ref()); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults failed on archived hash collision: %v", err)
	}

	if kept, err := st.Get(ctx, existing.Ref()); err != nil || kept.BoolProp("starred") || kept.StringProp("path") != "internal/a/alpha.go" {
		t.Fatalf("existing code_file altered by an unrelated archived file: rec=%+v err=%v", kept, err)
	}
	moved, err := st.Get(ctx, domain.Ref{Kind: domain.CodeFileKind, ID: "doc-collide-2"})
	if err != nil {
		t.Fatalf("archived file was not kept as code_file:doc-collide-2: %v", err)
	}
	if moved.StringProp("path") != "internal/b/beta.go" || !moved.BoolProp("starred") || !moved.BoolProp("archived") {
		t.Fatalf("relocated archived code_file props = %+v", moved.Props)
	}
}
