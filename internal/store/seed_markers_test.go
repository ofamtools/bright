package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedNounSchemaAndWave4CSettings(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	seedNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "seed"})
	if err != nil {
		t.Fatalf("get noun:seed: %v", err)
	}
	sc := seedNoun.NounSchema()
	if sc.Icon != "✦" {
		t.Errorf("noun:seed icon = %q, want ✦", sc.Icon)
	}
	if sc.Color != "emerald" {
		t.Errorf("noun:seed color = %q, want emerald", sc.Color)
	}
	wantCols := []string{"title", "version", "appliedAt", "appliedCount", "id"}
	if !reflect.DeepEqual(sc.Columns, wantCols) {
		t.Errorf("noun:seed columns = %v, want %v", sc.Columns, wantCols)
	}
	for _, prop := range []string{"title", "version", "appliedAt", "appliedCount"} {
		if _, ok := sc.PropertySpec(prop); !ok {
			t.Errorf("noun:seed missing property %q", prop)
		}
	}

	// Wave 4C settings
	tagSetting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tag_filter_active_only"})
	if err != nil {
		t.Fatalf("get setting ui.tag_filter_active_only: %v", err)
	}
	if !tagSetting.BoolProp("value") || tagSetting.StringProp("valueType") != "bool" || tagSetting.StringProp("category") != "tasks" {
		t.Errorf("ui.tag_filter_active_only unexpected props: %#v", tagSetting.Props)
	}

	shellSetting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "shell.default_output_mode"})
	if err != nil {
		t.Fatalf("get setting shell.default_output_mode: %v", err)
	}
	if shellSetting.StringProp("value") != "interactive" || shellSetting.StringProp("valueType") != "enum" || shellSetting.StringProp("category") != "agents" {
		t.Errorf("shell.default_output_mode unexpected props: %#v", shellSetting.Props)
	}
	wantOpts := []any{"interactive", "temp_artifact", "prompt_save"}
	if !reflect.DeepEqual(shellSetting.Props["options"], wantOpts) {
		t.Errorf("shell.default_output_mode options = %#v, want %#v", shellSetting.Props["options"], wantOpts)
	}
}

func TestApplySeedBatchOnce(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := ApplySeedBatchOnce(ctx, nil, "b1", "Nil Store", "1", nil); err == nil {
		t.Fatal("expected error for nil store")
	}
	if _, err := ApplySeedBatchOnce(ctx, st, "   ", "Empty ID", "1", nil); err == nil {
		t.Fatal("expected error for empty batchID")
	}

	// Failed batch must NOT record marker so future retry runs.
	boom := errors.New("boom")
	applied, err := ApplySeedBatchOnce(ctx, st, "batch-retry", "Retryable Batch", "1.0", func() (int, error) {
		return 0, boom
	})
	if !errors.Is(err, boom) || applied {
		t.Fatalf("failed batch = (applied=%v, err=%v), want (false, boom)", applied, err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "seed", ID: "batch-retry"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed batch should not create marker, got err=%v", err)
	}

	// First successful run executes fn and records seed:<batchID>.
	calls := 0
	applied, err = ApplySeedBatchOnce(ctx, st, "batch-retry", "Retryable Batch", "1.0", func() (int, error) {
		calls++
		_, err := st.Create(ctx, "note", "note-seed-1", map[string]any{"title": "Seeded Note"})
		return 1, err
	})
	if err != nil || !applied || calls != 1 {
		t.Fatalf("first run = (applied=%v, calls=%d, err=%v), want (true, 1, nil)", applied, calls, err)
	}

	marker, err := st.Get(ctx, domain.Ref{Kind: "seed", ID: "batch-retry"})
	if err != nil {
		t.Fatalf("get marker: %v", err)
	}
	if marker.StringProp("title") != "Retryable Batch" || marker.StringProp("version") != "1.0" || marker.IntProp("appliedCount") != 1 {
		t.Errorf("marker props = %#v", marker.Props)
	}
	if _, err := time.Parse(time.RFC3339, marker.StringProp("appliedAt")); err != nil {
		t.Errorf("marker appliedAt %q is not RFC3339: %v", marker.StringProp("appliedAt"), err)
	}

	// User deletes the seeded record; second run must skip cleanly and NOT resurrect it.
	if err := st.Delete(ctx, domain.Ref{Kind: "note", ID: "note-seed-1"}); err != nil {
		t.Fatal(err)
	}
	applied, err = ApplySeedBatchOnce(ctx, st, "batch-retry", "Retryable Batch", "1.0", func() (int, error) {
		calls++
		_, err := st.Create(ctx, "note", "note-seed-1", map[string]any{"title": "Resurrected"})
		return 1, err
	})
	if err != nil || applied || calls != 1 {
		t.Fatalf("second run = (applied=%v, calls=%d, err=%v), want (false, 1, nil)", applied, calls, err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "note", ID: "note-seed-1"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted seeded record was resurrected: err=%v", err)
	}
}

func TestSeedDefaultsTracksInitialBatchMarkerWithoutResurrectingDeletes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("first SeedDefaults: %v", err)
	}

	marker, err := st.Get(ctx, domain.Ref{Kind: "seed", ID: "starter-defaults-v1"})
	if err != nil {
		t.Fatalf("expected seed:starter-defaults-v1 marker: %v", err)
	}
	if marker.IntProp("appliedCount") <= 0 {
		t.Errorf("expected positive appliedCount, got %d", marker.IntProp("appliedCount"))
	}
	if _, err := time.Parse(time.RFC3339, marker.StringProp("appliedAt")); err != nil {
		t.Errorf("invalid appliedAt %q: %v", marker.StringProp("appliedAt"), err)
	}

	// User deletes one starter tag and edits another.
	if err := st.Delete(ctx, domain.Ref{Kind: "tag", ID: "tag-blocked"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "tag", ID: "tag-urgent"}, "description", "Owner custom description"); err != nil {
		t.Fatal(err)
	}

	// Re-running SeedDefaults must skip the already-applied starter batch.
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("second SeedDefaults: %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "tag", ID: "tag-blocked"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted starter tag was resurrected: err=%v", err)
	}
	urgent, err := st.Get(ctx, domain.Ref{Kind: "tag", ID: "tag-urgent"})
	if err != nil {
		t.Fatal(err)
	}
	if got := urgent.StringProp("description"); got != "Owner custom description" {
		t.Errorf("edited starter tag description overwritten to %q", got)
	}
}
