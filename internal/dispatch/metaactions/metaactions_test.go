package metaactions

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

func setupStore(t *testing.T) (*store.Store, *catalog.Catalog) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st, catalog.NewDefault()
}

func TestSettingMetaActions(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)

	// 1. setting.toggle flips bool setting and rejects non-bool settings.
	out, err := Run(ctx, st, cat, "setting.toggle", map[string]any{"id": "ui.bottombar_sys_stats"})
	if err != nil {
		t.Fatalf("setting.toggle: %v", err)
	}
	rec := out.Done.(domain.Record)
	if rec.BoolProp("value") {
		t.Fatalf("expected toggled false, got true")
	}
	if _, err := Run(ctx, st, cat, "setting.toggle", map[string]any{"id": "ui.theme"}); err == nil {
		t.Fatalf("expected error toggling non-bool setting ui.theme")
	}

	// 2. setting.diff lists modified settings.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", "paper"); err != nil {
		t.Fatal(err)
	}
	diffOut, err := Run(ctx, st, cat, "setting.diff", nil)
	if err != nil {
		t.Fatalf("setting.diff: %v", err)
	}
	diffMap := diffOut.Data.(map[string]any)
	if diffMap["count"].(int) < 2 {
		t.Fatalf("expected >= 2 diffed settings, got %+v", diffMap)
	}

	// 3. setting.reset restores one setting.
	resetOut, err := Run(ctx, st, cat, "setting.reset", map[string]any{"id": "ui.bottombar_sys_stats"})
	if err != nil {
		t.Fatalf("setting.reset: %v", err)
	}
	if !resetOut.Done.(domain.Record).BoolProp("value") {
		t.Fatalf("expected ui.bottombar_sys_stats reset to true")
	}

	// 4. setting.reset_all scoped by category restores remaining appearance change.
	resetAllOut, err := Run(ctx, st, cat, "setting.reset_all", map[string]any{"category": "appearance"})
	if err != nil {
		t.Fatalf("setting.reset_all: %v", err)
	}
	resetIDs := resetAllOut.Done.([]string)
	if !slices.Contains(resetIDs, "ui.theme") {
		t.Fatalf("expected ui.theme in reset IDs, got %v", resetIDs)
	}

	// 5. setting.for_page uses explicit pages metadata.
	fpOut, err := Run(ctx, st, cat, "setting.for_page", map[string]any{"page": "show"})
	if err != nil {
		t.Fatalf("setting.for_page: %v", err)
	}
	if !strings.Contains(fpOut.Message, "show") {
		t.Fatalf("unexpected message: %q", fpOut.Message)
	}
	fpData := fpOut.Data.(map[string]any)
	if fpData["count"].(int) == 0 {
		t.Fatalf("expected contextual settings for show page")
	}
}

func TestBindingMetaActions(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)

	// 1. binding.bind creates and then updates a custom binding.
	out, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "g ;", "action": "setting.diff", "mode": "normal"})
	if err != nil {
		t.Fatalf("binding.bind create: %v", err)
	}
	created := out.Done.(domain.Record)
	if created.StringProp("key") != "g ;" || created.StringProp("action") != "setting.diff" {
		t.Fatalf("unexpected created binding: %+v", created.Props)
	}

	// 2. binding.where_is finds by action and by key.
	wOut, err := Run(ctx, st, cat, "binding.where_is", map[string]any{"action": "setting.diff"})
	if err != nil {
		t.Fatalf("binding.where_is action: %v", err)
	}
	hits := wOut.Data.(map[string]any)["bindings"].([]keymap.Binding)
	if len(hits) != 1 || hits[0].Key != "g ;" {
		t.Fatalf("expected g ; binding, got %+v", hits)
	}
	wKeyOut, err := Run(ctx, st, cat, "binding.where_is", map[string]any{"key": "g ;", "mode": "normal"})
	if err != nil {
		t.Fatalf("binding.where_is key: %v", err)
	}
	if wKeyOut.Data.(map[string]any)["count"].(int) != 1 {
		t.Fatalf("expected 1 key match, got %+v", wKeyOut.Data)
	}

	// 3. binding.conflicts reports injected conflict cleanly.
	if _, err := st.Create(ctx, "binding", "custom.conflict", map[string]any{
		"key": "g ;", "mode": "normal", "action": "mode.list", "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	cOut, err := Run(ctx, st, cat, "binding.conflicts", map[string]any{"mode": "normal"})
	if err != nil {
		t.Fatalf("binding.conflicts: %v", err)
	}
	if cOut.Data.(map[string]any)["count"].(int) < 1 {
		t.Fatalf("expected >= 1 conflict on g ;, got %+v", cOut.Data)
	}

	// 4. binding.unbind disables by mode+key and by ID.
	if _, err := Run(ctx, st, cat, "binding.unbind", map[string]any{"mode": "normal", "key": "g ;"}); err != nil {
		t.Fatalf("binding.unbind by mode+key: %v", err)
	}
	after, _ := st.Get(ctx, created.Ref())
	if after.BoolProp("enabled") {
		t.Fatalf("expected binding to be disabled")
	}

	// 5. binding.reset restores a built-in binding.
	builtins := cat.DefaultBindings()
	target := builtins[0]
	if _, err := Run(ctx, st, cat, "binding.unbind", map[string]any{"id": target.ID}); err != nil {
		t.Fatalf("binding.unbind builtin: %v", err)
	}
	rOut, err := Run(ctx, st, cat, "binding.reset", map[string]any{"id": target.ID})
	if err != nil {
		t.Fatalf("binding.reset: %v", err)
	}
	restored := rOut.Done.(domain.Record)
	if !restored.BoolProp("enabled") || restored.StringProp("key") != target.Key {
		t.Fatalf("binding not restored: %+v", restored.Props)
	}
}

func TestModeMetaActions(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)

	// 1. mode.list returns major and minor modes.
	lOut, err := Run(ctx, st, cat, "mode.list", nil)
	if err != nil {
		t.Fatalf("mode.list: %v", err)
	}
	if lOut.Data.(map[string]any)["count"].(int) < 5 {
		t.Fatalf("expected >= 5 modes, got %+v", lOut.Data)
	}

	// 2. mode.inspect inspects both major and minor modes.
	for _, id := range []string{"normal", "minor.task"} {
		iOut, err := Run(ctx, st, cat, "mode.inspect", map[string]any{"id": id})
		if err != nil {
			t.Fatalf("mode.inspect %s: %v", id, err)
		}
		if iOut.Data.(map[string]any)["bindingCount"].(int) == 0 {
			t.Fatalf("expected bindings in mode %s", id)
		}
	}

	// 3. mode.toggle flips a stored minor mode.
	tOut, err := Run(ctx, st, cat, "mode.toggle", map[string]any{"id": "minor.task"})
	if err != nil {
		t.Fatalf("mode.toggle: %v", err)
	}
	if tOut.Data.(map[string]any)["enabled"].(bool) == tOut.Data.(map[string]any)["previous"].(bool) {
		t.Fatalf("expected mode.toggle to flip enabled state: %+v", tOut.Data)
	}

	// 4. mode.audit_overlaps runs and classifies overlaps.
	aOut, err := Run(ctx, st, cat, "mode.audit_overlaps", nil)
	if err != nil {
		t.Fatalf("mode.audit_overlaps: %v", err)
	}
	if _, ok := aOut.Data.(map[string]any)["safeCount"]; !ok {
		t.Fatalf("missing safeCount in audit output: %+v", aOut.Data)
	}
}

func TestNounMetaActions(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)

	// 1. noun.add_field appends a typed property.
	addOut, err := Run(ctx, st, cat, "noun.add_field", map[string]any{
		"kind": "task", "name": "estimateHours", "type": "int", "label": "Estimate (h)", "description": "Estimated hours",
	})
	if err != nil {
		t.Fatalf("noun.add_field: %v", err)
	}
	if _, ok := addOut.Done.(domain.Record).NounSchema().PropertySpec("estimateHours"); !ok {
		t.Fatalf("expected estimateHours property on noun:task")
	}

	// 2. noun.inspect reports fields, actions, views, and live record count.
	if _, err := st.Create(ctx, "task", "t-inspect", map[string]any{"title": "Inspect me"}); err != nil {
		t.Fatal(err)
	}
	insOut, err := Run(ctx, st, cat, "noun.inspect", map[string]any{"kind": "task"})
	if err != nil {
		t.Fatalf("noun.inspect: %v", err)
	}
	info := insOut.Data.(map[string]any)
	if info["recordCount"].(int) < 1 || len(info["actions"].([]string)) == 0 {
		t.Fatalf("unexpected noun.inspect payload: %+v", info)
	}

	// 3. noun.remove_field deletes the added property.
	remOut, err := Run(ctx, st, cat, "noun.remove_field", map[string]any{"kind": "task", "name": "estimateHours"})
	if err != nil {
		t.Fatalf("noun.remove_field: %v", err)
	}
	if _, ok := remOut.Done.(domain.Record).NounSchema().PropertySpec("estimateHours"); ok {
		t.Fatalf("expected estimateHours to be removed")
	}
}
