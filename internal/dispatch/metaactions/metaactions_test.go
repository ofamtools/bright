package metaactions

import (
	"context"
	"encoding/json"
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
	diffMap := diffOut.Data.(listing).fields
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
	fpData := fpOut.Data.(listing).fields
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
	hits := wOut.Data.(listing).fields["bindings"].([]keymap.Binding)
	if len(hits) != 1 || hits[0].Key != "g ;" {
		t.Fatalf("expected g ; binding, got %+v", hits)
	}
	wKeyOut, err := Run(ctx, st, cat, "binding.where_is", map[string]any{"key": "g ;", "mode": "normal"})
	if err != nil {
		t.Fatalf("binding.where_is key: %v", err)
	}
	if wKeyOut.Data.(listing).fields["count"].(int) != 1 {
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
	if cOut.Data.(listing).fields["count"].(int) < 1 {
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
	if lOut.Data.(listing).fields["count"].(int) < 5 {
		t.Fatalf("expected >= 5 modes, got %+v", lOut.Data)
	}

	// 2. mode.inspect inspects both major and minor modes.
	for _, id := range []string{"normal", "minor.task"} {
		iOut, err := Run(ctx, st, cat, "mode.inspect", map[string]any{"id": id})
		if err != nil {
			t.Fatalf("mode.inspect %s: %v", id, err)
		}
		if iOut.Data.(listing).fields["bindingCount"].(int) == 0 {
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
	if _, ok := aOut.Data.(listing).fields["safeCount"]; !ok {
		t.Fatalf("missing safeCount in audit output: %+v", aOut.Data)
	}
}

func TestClassifyOverlapsRespectsRingAndSubModePrecedence(t *testing.T) {
	clashes, safe := classifyOverlaps([]keymap.Binding{
		{Key: "r", Mode: "minor.task", Action: "task.run"},
		{Key: "r", Mode: "minor.page.releases", Action: "releases.refresh"},
		{Key: "tab", Mode: "minor.page.data.table", Action: "data.to_nouns"},
		{Key: "tab", Mode: "minor.page.data", Action: "data.next"},
		{Key: "x", Mode: "minor.page.data", Action: "data.one"},
		{Key: "x", Mode: "minor.page.data", Action: "data.two"},
	}, "")
	if len(clashes) != 1 || clashes[0].Key != "x" {
		t.Fatalf("expected exactly 1 same-ring clash on 'x', got clashes=%+v", clashes)
	}
	reasons := map[string]string{}
	for _, s := range safe {
		reasons[s.Key] = s.Reason
	}
	if reasons["r"] != "ring precedence" {
		t.Errorf("expected 'r' to be safe with reason 'ring precedence', got %q", reasons["r"])
	}
	if reasons["tab"] != "sub-mode precedence" {
		t.Errorf("expected 'tab' to be safe with reason 'sub-mode precedence', got %q", reasons["tab"])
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
	insOut, err := Run(ctx, st, cat, "noun.inspect", map[string]any{"id": "task"})
	if err != nil {
		t.Fatalf("noun.inspect: %v", err)
	}
	info := insOut.Data.(listing).fields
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

// A deleted or edited key comes back with everything it came with, also args and priority.
func TestBindingResetBringsBackAllOfTheDefault(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)
	defs := cat.DefaultBindings()
	withArgs := defs[slices.IndexFunc(defs, func(b keymap.Binding) bool { return len(b.Args) > 0 && b.Priority > 0 })]
	specs := cat.All()
	withKey := specs[slices.IndexFunc(specs, func(s catalog.ActionSpec) bool { return s.DefaultKey != "" })]
	for _, id := range []string{withArgs.ID, "spec." + withKey.ID} {
		ref := domain.Ref{Kind: "binding", ID: id}
		seeded, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Patch(ctx, ref, map[string]any{"args": map[string]any{"wrong": 1}, "priority": 999, "label": "", "enabled": false}); err != nil {
			t.Fatal(err)
		}
		check := func(how string) {
			out, err := Run(ctx, st, cat, "binding.reset", map[string]any{"id": id})
			if err != nil {
				t.Fatal(err)
			}
			got := out.Done.(domain.Record)
			for _, prop := range []string{"key", "mode", "action", "when", "label", "args", "priority", "enabled", "builtin", "seeded"} {
				if g, w := domain.FormatValue(got.Props[prop]), domain.FormatValue(seeded.Props[prop]); g != w {
					t.Errorf("%s %s: %s = %q, want %q", how, id, prop, g, w)
				}
			}
			def, ok := cat.DefaultBinding(id)
			if !ok || got.StringProp("seeded") != def.Mark() || catalog.BindingMark(got.Props) != def.Mark() {
				t.Errorf("%s %s: seeded=%q mark=%q want=%q", how, id, got.StringProp("seeded"), catalog.BindingMark(got.Props), def.Mark())
			}
		}
		check("edited")
		if err := st.Delete(ctx, ref); err != nil {
			t.Fatal(err)
		}
		check("deleted")
	}
}

func TestBindingUnbindReadsRecordsLikeTheResolver(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)
	rec, err := st.Create(ctx, "binding", "custom.bare", map[string]any{"key": "g ;", "action": "mode.list"})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "g ;", "action": "setting.diff"}); err != nil || out.Done.(domain.Record).ID != rec.ID {
		t.Fatalf("bind made a second binding: %+v, %v", out, err)
	}
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{"enabled": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, st, cat, "binding.unbind", map[string]any{"key": "g ;"}); err != nil {
		t.Fatal(err)
	}
}

// Each answer with rows prints them in the CLI, and keeps its fields in --json.
func TestListingsPrintTheirRows(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", "paper"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mode.list", "setting.diff"} {
		if _, err := st.Create(ctx, "binding", "", map[string]any{"key": "g ;", "action": key}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		id, row, field string
		args           map[string]any
	}{
		{"setting.diff", "ui.theme", "settings", nil},
		{"setting.for_page", "ui.tasks_hub_split", "settings", map[string]any{"page": "tasks"}},
		{"binding.conflicts", "g ;", "conflicts", nil},
		{"binding.where_is", "mode.list", "bindings", map[string]any{"key": "g ;"}},
		{"mode.list", "minor.task", "modes", nil},
		{"mode.inspect", "task.cycle_status", "bindings", map[string]any{"id": "minor.task"}},
		{"mode.audit_overlaps", "disjoint guards", "safeOverlaps", nil},
		{"noun.inspect", "parentId", "properties", map[string]any{"id": "task"}},
	} {
		out, err := Run(ctx, st, cat, c.id, c.args)
		if err != nil {
			t.Fatal(err)
		}
		if text := out.Data.(interface{ Table() string }).Table(); !strings.Contains(text, c.row) {
			t.Errorf("%s does not print %q:\n%s", c.id, c.row, text)
		}
		raw, err := json.Marshal(out.Data)
		var fields map[string]any
		if err != nil || json.Unmarshal(raw, &fields) != nil || fields[c.field] == nil {
			t.Errorf("%s has no %q in its JSON: %v", c.id, c.field, err)
		}
	}
}

func TestBindingBindTermKeyReservationWarningsAndOptOut(t *testing.T) {
	ctx := context.Background()
	st, cat := setupStore(t)

	// Binding a reserved super+ key succeeds (never blocked) and attaches a non-blocking warning.
	out, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "super+w", "action": "setting.diff", "mode": "normal"})
	if err != nil {
		t.Fatalf("binding.bind super+w must not block: %v", err)
	}
	rec := out.Done.(domain.Record)
	if rec.StringProp("key") != "super+w" || rec.StringProp("action") != "setting.diff" {
		t.Fatalf("unexpected bound record: %+v", rec.Props)
	}
	if len(out.Warnings) == 0 || !strings.Contains(out.Warnings[0], "super+w") {
		t.Fatalf("expected non-blocking termkey warning for super+w, got %q", out.Warnings)
	}

	// Updating an existing reserved binding also carries the warning.
	upd, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "super+w", "action": "mode.list", "mode": "normal"})
	if err != nil || len(upd.Warnings) == 0 {
		t.Fatalf("expected update of super+w to succeed with warning, err=%v warnings=%q", err, upd.Warnings)
	}

	// Non-reserved key emits zero warnings.
	plain, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "f15", "action": "mode.list", "mode": "normal"})
	if err != nil || len(plain.Warnings) != 0 {
		t.Fatalf("expected no warnings for f15, err=%v warnings=%q", err, plain.Warnings)
	}

	// Opt-out setting ui.bindings_termkey_warnings=false suppresses warnings.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.BindingsTermkeyWarningsSetting}, "value", false); err != nil {
		t.Fatalf("disable %s: %v", domain.BindingsTermkeyWarningsSetting, err)
	}
	muted, err := Run(ctx, st, cat, "binding.bind", map[string]any{"key": "super+c", "action": "mode.list", "mode": "normal"})
	if err != nil || len(muted.Warnings) != 0 {
		t.Fatalf("expected zero warnings when %s=false, err=%v warnings=%q", domain.BindingsTermkeyWarningsSetting, err, muted.Warnings)
	}
}
