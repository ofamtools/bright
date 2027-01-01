package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMigrateBrightToMabuchiiIsIdempotentAndPreservesState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Populate a pre-Wave-B database with legacy bright markers, queue, bindings, ignore rules, and setBy props.
	if _, err := st.Create(ctx, "data_version", "bright", map[string]any{"title": "Saved data", "version": "v0.3.372"}); err != nil {
		t.Fatalf("create legacy data_version: %v", err)
	}
	if _, err := st.Create(ctx, "seed", "came-with-bright.pipeline.release-what-is-ready", map[string]any{"title": "seed", "body": "{}"}); err != nil {
		t.Fatalf("create legacy pipeline seed: %v", err)
	}
	if _, err := st.Create(ctx, "seed", "came-with-bright.queue.bright-goes-out", map[string]any{"title": "seed", "body": "{}"}); err != nil {
		t.Fatalf("create legacy queue seed: %v", err)
	}
	if _, err := st.Create(ctx, "queue", "bright-goes-out", map[string]any{"title": "Release Mabuchii", "held": true}); err != nil {
		t.Fatalf("create legacy queue: %v", err)
	}
	if _, err := st.Create(ctx, "queue_entry", "qe-1", map[string]any{"title": "Branch A", "queueId": "bright-goes-out"}); err != nil {
		t.Fatalf("create legacy queue_entry: %v", err)
	}
	if _, err := st.Create(ctx, "setting", "releases.queue", map[string]any{"title": "Releases: Queue to Watch", "value": "bright-goes-out"}); err != nil {
		t.Fatalf("create legacy setting: %v", err)
	}
	if _, err := st.Create(ctx, "binding", "spec.file.open_bright", map[string]any{
		"title": "open in mabuchii", "mode": "minor.file", "key": "O", "action": "file.open_bright", "builtin": true,
	}); err != nil {
		t.Fatalf("create legacy file binding: %v", err)
	}
	if _, err := st.Create(ctx, "binding", "spec.dir.open_bright", map[string]any{
		"title": "open in mabuchii", "mode": "minor.dir", "key": "o", "action": "dir.open_bright", "builtin": true,
	}); err != nil {
		t.Fatalf("create legacy dir binding: %v", err)
	}
	if _, err := st.Create(ctx, "ignore_rule", "ignore-bright-runs", map[string]any{
		"title": "Mabuchii Pipeline Run Artifacts", "matchKind": "glob", "pattern": "**/.local/share/bright/runs/**", "enabled": false,
	}); err != nil {
		t.Fatalf("create legacy ignore_rule: %v", err)
	}
	if _, err := st.Create(ctx, "ignore_rule", "ignore-bright-release-cache", map[string]any{
		"title": "Mabuchii Release Cache Files", "matchKind": "glob", "pattern": "**/.cache/bright-release/**", "enabled": true,
	}); err != nil {
		t.Fatalf("create legacy ignore_rule cache: %v", err)
	}
	if _, err := st.Create(ctx, "repo", "repo-1", map[string]any{"title": "mabuchii", "defaultBranchSetBy": "bright"}); err != nil {
		t.Fatalf("create legacy repo: %v", err)
	}

	// SavedBy must read legacy data_version:bright even before SeedDefaults runs.
	if saved, err := st.SavedBy(ctx); err != nil || saved != "v0.3.372" {
		t.Fatalf("SavedBy before migration = (%q, %v), want (v0.3.372, nil)", saved, err)
	}

	// Run SeedDefaults twice to verify full migration + idempotency.
	for i := range 2 {
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatalf("SeedDefaults pass %d: %v", i+1, err)
		}
	}

	// Verify old IDs are gone.
	for _, old := range []domain.Ref{
		{Kind: "data_version", ID: "bright"},
		{Kind: "seed", ID: "came-with-bright.pipeline.release-what-is-ready"},
		{Kind: "seed", ID: "came-with-bright.queue.bright-goes-out"},
		{Kind: "queue", ID: "bright-goes-out"},
		{Kind: "binding", ID: "spec.file.open_bright"},
		{Kind: "binding", ID: "spec.dir.open_bright"},
		{Kind: "ignore_rule", ID: "ignore-bright-runs"},
		{Kind: "ignore_rule", ID: "ignore-bright-release-cache"},
	} {
		if _, err := st.Get(ctx, old); err == nil {
			t.Errorf("legacy record %s still exists after migration", old)
		}
	}

	// Verify migrated records exist and preserved user state/customizations.
	if dv, err := st.Get(ctx, domain.Ref{Kind: "data_version", ID: "mabuchii"}); err != nil || dv.StringProp("version") != "v0.3.372" {
		t.Fatalf("migrated data_version = (%+v, %v)", dv, err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "seed", ID: "came-with-mabuchii.pipeline.release-what-is-ready"}); err != nil {
		t.Errorf("missing migrated pipeline seed: %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "seed", ID: "came-with-mabuchii.queue.mabuchii-goes-out"}); err != nil {
		t.Errorf("missing migrated queue seed: %v", err)
	}
	if q, err := st.Get(ctx, domain.Ref{Kind: "queue", ID: "mabuchii-goes-out"}); err != nil || !q.BoolProp("held") {
		t.Errorf("migrated queue should preserve held=true, got (%+v, %v)", q, err)
	}
	if qe, err := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: "qe-1"}); err != nil || qe.StringProp("queueId") != "mabuchii-goes-out" {
		t.Errorf("migrated queue_entry queueId = %q, want mabuchii-goes-out", qe.StringProp("queueId"))
	}
	if setRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "releases.queue"}); err != nil || setRec.StringProp("value") != "mabuchii-goes-out" {
		t.Errorf("releases.queue = %q, want mabuchii-goes-out", setRec.StringProp("value"))
	}
	if fb, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.file.open_mabuchii"}); err != nil || fb.StringProp("action") != "file.open_mabuchii" || fb.StringProp("key") != "O" {
		t.Errorf("migrated file binding should preserve custom key 'O' and update action, got (%+v, %v)", fb, err)
	}
	if db, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.dir.open_mabuchii"}); err != nil || db.StringProp("action") != "dir.open_mabuchii" {
		t.Errorf("migrated dir binding = (%+v, %v)", db, err)
	}
	if ir, err := st.Get(ctx, domain.Ref{Kind: "ignore_rule", ID: "ignore-mabuchii-runs"}); err != nil || ir.StringProp("pattern") != "**/.local/share/mabuchii/runs/**" || ir.BoolProp("enabled") {
		t.Errorf("migrated ignore-mabuchii-runs should preserve enabled=false and update pattern, got (%+v, %v)", ir, err)
	}
	if repo, err := st.Get(ctx, domain.Ref{Kind: "repo", ID: "repo-1"}); err != nil || repo.StringProp("defaultBranchSetBy") != SetByMabuchii {
		t.Errorf("migrated repo defaultBranchSetBy = %q, want %q", repo.StringProp("defaultBranchSetBy"), SetByMabuchii)
	}
}
