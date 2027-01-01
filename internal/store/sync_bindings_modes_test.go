package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func roundTripPropsJSON(t *testing.T, props map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(props)
	if err != nil {
		t.Fatalf("marshal props: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal props: %v", err)
	}
	return out
}

func TestFreshSeedStampsBuiltinBindingsAndModes(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Schema properties exist as first-class noun properties.
	bindingNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "binding"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bindingNoun.NounSchema().PropertySpec("seeded"); !ok {
		t.Errorf("noun:binding missing seeded property")
	}
	modeNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "mode"})
	if err != nil {
		t.Fatal(err)
	}
	for _, prop := range []string{"builtin", "seeded"} {
		if _, ok := modeNoun.NounSchema().PropertySpec(prop); !ok {
			t.Errorf("noun:mode missing %s property", prop)
		}
	}

	// Every built-in binding is stamped with builtin=true and matching seeded mark,
	// and JSON round-trip preserves BindingMark identically.
	defaults := allBuiltinBindings()
	for id, def := range defaults {
		rec, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: id})
		if err != nil {
			t.Fatalf("missing seeded binding %s: %v", id, err)
		}
		if !rec.BoolProp("builtin") {
			t.Errorf("binding %s builtin=false", id)
		}
		wantMark := def.Mark()
		if len(wantMark) != 16 {
			t.Fatalf("binding %s mark %q is not 16 hex chars", id, wantMark)
		}
		if got := rec.StringProp("seeded"); got != wantMark {
			t.Errorf("binding %s seeded=%q, want %q", id, got, wantMark)
		}
		if got := catalog.BindingMark(rec.Props); got != wantMark {
			t.Errorf("binding %s BindingMark(rec.Props)=%q, want %q", id, got, wantMark)
		}
		if got := catalog.BindingMark(roundTripPropsJSON(t, def.Props())); got != wantMark {
			t.Errorf("binding %s JSON round-trip mark=%q, want %q", id, got, wantMark)
		}
	}

	// BindingMark must distinguish enabled=false from enabled=true (e.g. binding.unbind).
	sampleDef := defaults["bind.motion.normal.down"]
	disabledProps := sampleDef.Props()
	disabledProps["enabled"] = false
	if catalog.BindingMark(disabledProps) == sampleDef.Mark() {
		t.Errorf("BindingMark failed to distinguish enabled=false from enabled=true")
	}

	// Every built-in mode (including minor.decision) is stamped with builtin=true and matching seeded mark.
	builtinModes := allBuiltinModes()
	for id, defProps := range builtinModes {
		rec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id})
		if err != nil {
			t.Fatalf("missing seeded mode %s: %v", id, err)
		}
		if rec.Kind != "mode" {
			t.Errorf("mode %s has kind=%q, want mode", id, rec.Kind)
		}
		if !rec.BoolProp("builtin") {
			t.Errorf("mode %s builtin=false", id)
		}
		wantMark := ModeMark(defProps)
		if len(wantMark) != 16 {
			t.Fatalf("mode %s mark %q is not 16 hex chars", id, wantMark)
		}
		if got := rec.StringProp("seeded"); got != wantMark {
			t.Errorf("mode %s seeded=%q, want %q", id, got, wantMark)
		}
		if got := ModeMark(rec.Props); got != wantMark {
			t.Errorf("mode %s ModeMark(rec.Props)=%q, want %q", id, got, wantMark)
		}
		if got := ModeMark(roundTripPropsJSON(t, modeSyncProps(defProps))); got != wantMark {
			t.Errorf("mode %s JSON round-trip mark=%q, want %q", id, got, wantMark)
		}
	}

	// ModeMark must distinguish enabled=false from enabled=true (e.g. mode.toggle).
	taskMode := modeSyncProps(builtinModes["minor.task"])
	taskMode["enabled"] = false
	if ModeMark(taskMode) == ModeMark(builtinModes["minor.task"]) {
		t.Errorf("ModeMark failed to distinguish enabled=false from enabled=true")
	}
}

func TestPostSeededUntouchedBindingSyncsAndClearsStaleArgs(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Choose a built-in binding with no args in the current catalog so we also verify stale args get cleared.
	defaults := allBuiltinBindings()
	var target catalog.DefaultBinding
	for _, def := range defaults {
		if len(def.Args) == 0 && def.Mode != "normal" {
			target = def
			break
		}
	}
	if target.ID == "" {
		t.Fatal("failed to find a non-normal binding without args")
	}

	// Simulate an older version's untouched built-in: different key/mode/action/when/label/priority/stale args,
	// with `seeded` matching that older content.
	oldProps := map[string]any{
		"key":      "alt+f12",
		"mode":     "normal",
		"action":   "ui.noop.old",
		"when":     "oldGuard==true",
		"label":    "old label",
		"priority": 99,
		"args":     map[string]any{"stale": "value"},
		"enabled":  true,
		"builtin":  true,
	}
	oldProps["seeded"] = catalog.BindingMark(oldProps)
	ref := domain.Ref{Kind: "binding", ID: target.ID}
	if _, err := st.Patch(Automatic(ctx), ref, oldProps); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.StringProp("key") != target.Key || got.StringProp("mode") != target.Mode ||
		got.StringProp("action") != target.Action || got.StringProp("when") != target.When ||
		got.StringProp("label") != target.Label || got.IntProp("priority") != target.Priority {
		t.Errorf("untouched binding not synced: got=%+v want=%+v", got.Props, target)
	}
	if got.Props["args"] != nil {
		t.Errorf("stale args were not cleared: got %#v", got.Props["args"])
	}
	if got.StringProp("seeded") != target.Mark() || catalog.BindingMark(got.Props) != target.Mark() {
		t.Errorf("mark mismatch after sync: seeded=%q mark=%q want=%q", got.StringProp("seeded"), catalog.BindingMark(got.Props), target.Mark())
	}
}

func TestPostSeededUntouchedRemovedBuiltinBindingIsRetired(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	removedProps := map[string]any{
		"key": "g X", "mode": "normal", "action": "ui.removed.action", "label": "old",
		"priority": 10, "enabled": true, "builtin": true,
	}
	removedProps["seeded"] = catalog.BindingMark(removedProps)
	ref := domain.Ref{Kind: "binding", ID: "bind.removed.from.catalog"}
	if _, err := st.Create(Automatic(ctx), "binding", ref.ID, removedProps); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected retired untouched built-in binding to be deleted, got err=%v", err)
	}
}

func TestPostSeededUserEditedAndCustomBindingsArePreserved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// 1. User-edited key/when/mode on built-in bindings (mark no longer matches seeded).
	keyRef := domain.Ref{Kind: "binding", ID: "bind.motion.normal.down"}
	if _, err := st.SetProperty(ctx, keyRef, "key", "alt+j"); err != nil {
		t.Fatal(err)
	}
	whenRef := domain.Ref{Kind: "binding", ID: "bind.motion.normal.up"}
	if _, err := st.SetProperty(ctx, whenRef, "when", "customFact"); err != nil {
		t.Fatal(err)
	}
	modeRef := domain.Ref{Kind: "binding", ID: "bind.motion.normal.left"}
	if _, err := st.SetProperty(ctx, modeRef, "mode", "picker"); err != nil {
		t.Fatal(err)
	}
	// 2. Disabled built-in binding (binding.unbind sets enabled=false).
	disabledRef := domain.Ref{Kind: "binding", ID: "bind.motion.normal.right"}
	if _, err := st.SetProperty(ctx, disabledRef, "enabled", false); err != nil {
		t.Fatal(err)
	}
	// 3. Archived built-in binding (even if untouched or removed from catalog).
	archRef := domain.Ref{Kind: "binding", ID: "bind.removed.archived"}
	archProps := map[string]any{
		"key": "g Y", "mode": "normal", "action": "ui.old", "label": "old", "enabled": true, "builtin": true,
	}
	archProps["seeded"] = catalog.BindingMark(archProps)
	if _, err := st.Create(Automatic(ctx), "binding", archRef.ID, archProps); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Archive(ctx, archRef); err != nil {
		t.Fatal(err)
	}
	// 4. User-edited removed built-in binding must NOT be retired.
	editedRemovedRef := domain.Ref{Kind: "binding", ID: "bind.removed.user_edited"}
	editedRemovedProps := map[string]any{
		"key": "g Z", "mode": "normal", "action": "ui.old", "label": "old", "enabled": true, "builtin": true,
	}
	editedRemovedProps["seeded"] = catalog.BindingMark(editedRemovedProps)
	if _, err := st.Create(Automatic(ctx), "binding", editedRemovedRef.ID, editedRemovedProps); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, editedRemovedRef, "key", "alt+z"); err != nil {
		t.Fatal(err)
	}
	// 5. Custom user binding (builtin: false) must NEVER be overwritten or retired.
	customRef := domain.Ref{Kind: "binding", ID: "bind.user.custom"}
	if _, err := st.Create(ctx, "binding", customRef.ID, map[string]any{
		"key": "alt+q", "mode": "normal", "action": "mode.list", "label": "custom", "enabled": true, "builtin": false,
	}); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	if rec, err := st.Get(ctx, keyRef); err != nil || rec.StringProp("key") != "alt+j" {
		t.Errorf("edited key overwritten: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, whenRef); err != nil || rec.StringProp("when") != "customFact" {
		t.Errorf("edited when overwritten: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, modeRef); err != nil || rec.StringProp("mode") != "picker" {
		t.Errorf("edited mode overwritten: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, disabledRef); err != nil || rec.BoolProp("enabled") {
		t.Errorf("disabled binding re-enabled: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, archRef); err != nil || !rec.BoolProp("archived") {
		t.Errorf("archived binding altered or deleted: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, editedRemovedRef); err != nil || rec.StringProp("key") != "alt+z" {
		t.Errorf("user-edited removed binding altered or deleted: %v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, customRef); err != nil || rec.StringProp("key") != "alt+q" || rec.BoolProp("builtin") {
		t.Errorf("custom binding altered or deleted: %v %v", rec.Props, err)
	}
}

func TestLegacyPreSeededBindingUpgradeAdoptRetireAndPreserve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	defaults := allBuiltinBindings()
	driftedDef := defaults["bind.motion.normal.down"]
	adoptDef := defaults["bind.picker.facet_next"]
	editedDef := defaults["bind.motion.normal.up"]
	disabledDef := defaults["bind.motion.normal.left"]

	// 1. Legacy untouched built-in with drifted when/mode (no seeded mark, no user update event).
	driftedRef := domain.Ref{Kind: "binding", ID: driftedDef.ID}
	if _, err := st.Create(Automatic(ctx), "binding", driftedRef.ID, map[string]any{
		"key": "j", "mode": "picker", "action": driftedDef.Action, "when": "legacyGuard",
		"label": driftedDef.Label, "priority": 5, "enabled": true, "builtin": true,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Legacy retired built-in (builtin=true, no seeded, no user update, absent from defaults).
	retiredRef := domain.Ref{Kind: "binding", ID: "bind.legacy.retired"}
	if _, err := st.Create(Automatic(ctx), "binding", retiredRef.ID, map[string]any{
		"key": "g W", "mode": "normal", "action": "ui.gone", "label": "gone", "enabled": true, "builtin": true,
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Legacy exact-match binding missing builtin=true (like bind.picker.facet_next) -> safe adoption.
	adoptRef := domain.Ref{Kind: "binding", ID: adoptDef.ID}
	adoptProps := adoptDef.Props()
	delete(adoptProps, "builtin")
	delete(adoptProps, "seeded")
	if _, err := st.Create(Automatic(ctx), "binding", adoptRef.ID, adoptProps); err != nil {
		t.Fatal(err)
	}

	// 4. Legacy user-edited built-in (non-automatic record.updated event) -> preserved!
	editedRef := domain.Ref{Kind: "binding", ID: editedDef.ID}
	if _, err := st.Create(Automatic(ctx), "binding", editedRef.ID, map[string]any{
		"key": "k", "mode": "normal", "action": editedDef.Action, "label": editedDef.Label,
		"priority": 5, "enabled": true, "builtin": true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, editedRef, "key", "alt+k"); err != nil {
		t.Fatal(err)
	}

	// 5. Legacy user-edited retired built-in -> preserved (not deleted)!
	editedRetiredRef := domain.Ref{Kind: "binding", ID: "bind.legacy.retired_edited"}
	if _, err := st.Create(Automatic(ctx), "binding", editedRetiredRef.ID, map[string]any{
		"key": "g V", "mode": "normal", "action": "ui.gone", "label": "gone", "enabled": true, "builtin": true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, editedRetiredRef, "key", "alt+v"); err != nil {
		t.Fatal(err)
	}

	// 6. Legacy disabled built-in (enabled=false, no update event) -> preserved!
	disabledRef := domain.Ref{Kind: "binding", ID: disabledDef.ID}
	if _, err := st.Create(Automatic(ctx), "binding", disabledRef.ID, map[string]any{
		"key": "h", "mode": "normal", "action": disabledDef.Action, "label": disabledDef.Label,
		"priority": 5, "enabled": false, "builtin": true,
	}); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Verify drifted synced + stamped.
	if rec, err := st.Get(ctx, driftedRef); err != nil || rec.StringProp("mode") != driftedDef.Mode ||
		rec.StringProp("when") != driftedDef.When || rec.StringProp("seeded") != driftedDef.Mark() {
		t.Errorf("legacy drifted binding not synced: %+v %v", rec.Props, err)
	}
	// Verify retired deleted.
	if _, err := st.Get(ctx, retiredRef); !errors.Is(err, ErrNotFound) {
		t.Errorf("legacy retired built-in binding was not deleted: err=%v", err)
	}
	// Verify exact-match missing-builtin adopted.
	if rec, err := st.Get(ctx, adoptRef); err != nil || !rec.BoolProp("builtin") || rec.StringProp("seeded") != adoptDef.Mark() {
		t.Errorf("bind.picker.facet_next not adopted: %+v %v", rec.Props, err)
	}
	// Verify user-edited preserved.
	if rec, err := st.Get(ctx, editedRef); err != nil || rec.StringProp("key") != "alt+k" {
		t.Errorf("legacy user-edited binding overwritten: %+v %v", rec.Props, err)
	}
	// Verify user-edited retired preserved.
	if rec, err := st.Get(ctx, editedRetiredRef); err != nil || rec.StringProp("key") != "alt+v" {
		t.Errorf("legacy user-edited retired binding deleted or overwritten: %+v %v", rec.Props, err)
	}
	// Verify disabled preserved.
	if rec, err := st.Get(ctx, disabledRef); err != nil || rec.BoolProp("enabled") {
		t.Errorf("legacy disabled binding overwritten: %+v %v", rec.Props, err)
	}
}

func TestBuiltinModesSyncRetireAndPreserve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	builtinModes := allBuiltinModes()

	// 1. Legacy untouched built-in mode with drifted when (minor.trait.grid) -> synced & stamped.
	gridRef := domain.Ref{Kind: "mode", ID: "minor.trait.grid"}
	if _, err := st.Create(Automatic(ctx), "mode", gridRef.ID, map[string]any{
		"title": "2D Grid Trait Mode", "targetKind": "", "when": "keyboxGrid==true",
		"enabled": true, "priority": 40, "description": "old desc",
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Legacy untouched built-in mode whose JSON includes "kind": "minor" (minor.branch) -> synced & stays kind="mode".
	branchRef := domain.Ref{Kind: "mode", ID: "minor.branch"}
	if _, err := st.Create(Automatic(ctx), "mode", branchRef.ID, map[string]any{
		"title": "Branch Mode", "targetKind": "", "when": "oldBranchGuard",
		"enabled": true, "priority": 58, "description": "old",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Legacy auto-created retired mode (minor.page.questions_before) -> deleted.
	retiredModeRef := domain.Ref{Kind: "mode", ID: "minor.page.questions_before"}
	if _, err := st.Create(Automatic(ctx), "mode", retiredModeRef.ID, map[string]any{
		"title": "Old Questions Page Mode", "when": "page==questions", "enabled": true, "priority": 50,
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Legacy user-created custom mode -> NEVER deleted.
	customModeRef := domain.Ref{Kind: "mode", ID: "minor.user.custom"}
	if _, err := st.Create(ctx, "mode", customModeRef.ID, map[string]any{
		"title": "My Custom Mode", "when": "page==tasks", "enabled": true, "priority": 55,
	}); err != nil {
		t.Fatal(err)
	}

	// 5. Legacy user-edited built-in mode (minor.trait.split) -> preserved.
	splitRef := domain.Ref{Kind: "mode", ID: "minor.trait.split"}
	if _, err := st.Create(Automatic(ctx), "mode", splitRef.ID, map[string]any{
		"title": "Split Layout Trait Mode", "when": "hasSplit==true", "enabled": true, "priority": 40,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, splitRef, "when", "myCustomSplit"); err != nil {
		t.Fatal(err)
	}

	// 6. Legacy disabled built-in mode (minor.trait.tree) -> preserved.
	treeRef := domain.Ref{Kind: "mode", ID: "minor.trait.tree"}
	if _, err := st.Create(Automatic(ctx), "mode", treeRef.ID, map[string]any{
		"title": "Tree View Trait Mode", "when": "focusedKind==task", "enabled": false, "priority": 40,
	}); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Verify legacy syncs & retirements.
	if rec, err := st.Get(ctx, gridRef); err != nil || !rec.BoolProp("builtin") ||
		rec.StringProp("when") != builtinModes["minor.trait.grid"]["when"] ||
		rec.StringProp("seeded") != ModeMark(builtinModes["minor.trait.grid"]) {
		t.Errorf("minor.trait.grid not synced: %+v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, branchRef); err != nil || rec.Kind != "mode" || !rec.BoolProp("builtin") ||
		rec.StringProp("when") != builtinModes["minor.branch"]["when"] ||
		rec.StringProp("seeded") != ModeMark(builtinModes["minor.branch"]) {
		t.Errorf("minor.branch not synced cleanly as kind=mode: kind=%q props=%+v err=%v", rec.Kind, rec.Props, err)
	}
	if _, err := st.Get(ctx, retiredModeRef); !errors.Is(err, ErrNotFound) {
		t.Errorf("auto-created retired mode minor.page.questions_before was not deleted: err=%v", err)
	}
	if rec, err := st.Get(ctx, customModeRef); err != nil || rec.StringProp("title") != "My Custom Mode" {
		t.Errorf("user custom mode altered or deleted: %+v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, splitRef); err != nil || rec.StringProp("when") != "myCustomSplit" {
		t.Errorf("legacy user-edited mode overwritten: %+v %v", rec.Props, err)
	}
	if rec, err := st.Get(ctx, treeRef); err != nil || rec.BoolProp("enabled") {
		t.Errorf("legacy disabled mode overwritten: %+v %v", rec.Props, err)
	}

	// Post-seeded mode scenarios:
	// a) Untouched older built-in mode upgrades.
	tabsRef := domain.Ref{Kind: "mode", ID: "minor.trait.tabs"}
	oldTabs := map[string]any{
		"title": "Old Tabs", "targetKind": "", "when": "oldTabs==true",
		"enabled": true, "priority": 40, "description": "old", "builtin": true,
	}
	oldTabs["seeded"] = ModeMark(oldTabs)
	if _, err := st.Patch(Automatic(ctx), tabsRef, oldTabs); err != nil {
		t.Fatal(err)
	}
	// b) Post-seeded untouched removed built-in mode is retired.
	postRetiredRef := domain.Ref{Kind: "mode", ID: "minor.removed.post_seeded"}
	postRetired := map[string]any{
		"title": "Removed Mode", "when": "never", "enabled": true, "priority": 50, "builtin": true,
	}
	postRetired["seeded"] = ModeMark(postRetired)
	if _, err := st.Create(Automatic(ctx), "mode", postRetiredRef.ID, postRetired); err != nil {
		t.Fatal(err)
	}
	// c) Post-seeded user-toggled (disabled) built-in mode is preserved.
	viewsRef := domain.Ref{Kind: "mode", ID: "minor.trait.views"}
	if _, err := st.SetProperty(ctx, viewsRef, "enabled", false); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if rec, err := st.Get(ctx, tabsRef); err != nil ||
		rec.StringProp("when") != builtinModes["minor.trait.tabs"]["when"] ||
		rec.StringProp("seeded") != ModeMark(builtinModes["minor.trait.tabs"]) {
		t.Errorf("post-seeded untouched mode not synced: %+v %v", rec.Props, err)
	}
	if _, err := st.Get(ctx, postRetiredRef); !errors.Is(err, ErrNotFound) {
		t.Errorf("post-seeded retired mode was not deleted: err=%v", err)
	}
	if rec, err := st.Get(ctx, viewsRef); err != nil || rec.BoolProp("enabled") {
		t.Errorf("post-seeded disabled mode was overwritten: %+v %v", rec.Props, err)
	}
}

func TestSeedDefaultsAndMoveOnAreIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "idempotent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.MoveOn(ctx); err != nil {
		t.Fatal(err)
	}

	// Direct binding/mode syncs must perform zero writes and never advance the epoch.
	epochBeforeSync := st.Epoch()
	if err := st.syncBuiltinBindings(Automatic(ctx)); err != nil {
		t.Fatal(err)
	}
	if err := st.syncBuiltinModes(Automatic(ctx)); err != nil {
		t.Fatal(err)
	}
	if got := st.Epoch(); got != epochBeforeSync {
		t.Fatalf("syncBuiltinBindings/syncBuiltinModes were not idempotent: epoch %d != %d", got, epochBeforeSync)
	}

	latestSeq := func() int64 {
		evs, err := st.Events(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) == 0 {
			return 0
		}
		return evs[0].Seq
	}
	seqAfterFirst := latestSeq()

	var secondEvents []domain.Event
	unsub := st.Subscribe(func(ev domain.Event) { secondEvents = append(secondEvents, ev) })
	if err := SeedDefaults(ctx, st); err != nil {
		unsub()
		t.Fatal(err)
	}
	if err := st.MoveOn(ctx); err != nil {
		unsub()
		t.Fatal(err)
	}
	unsub()
	if got := latestSeq(); got != seqAfterFirst || len(secondEvents) != 0 {
		t.Fatalf("second SeedDefaults/MoveOn wrote events: seq %d != %d, events=%+v", got, seqAfterFirst, secondEvents)
	}
}

func TestBindingResetRestoresSyncEligibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	def := allBuiltinBindings()["bind.motion.normal.down"]
	ref := domain.Ref{Kind: "binding", ID: def.ID}

	// User edits the binding -> future SeedDefaults leaves it untouched.
	if _, err := st.Patch(ctx, ref, map[string]any{"key": "alt+j", "builtin": false}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if rec, err := st.Get(ctx, ref); err != nil || rec.StringProp("key") != "alt+j" {
		t.Fatalf("expected user edit to survive SeedDefaults, got %+v %v", rec.Props, err)
	}

	// Reset via def.Props() (exact path used by metaactions binding.reset) restores builtin=true and seeded=def.Mark().
	resetRec, err := st.Upsert(ctx, "binding", def.ID, def.Props())
	if err != nil {
		t.Fatal(err)
	}
	if !resetRec.BoolProp("builtin") || resetRec.StringProp("seeded") != def.Mark() || catalog.BindingMark(resetRec.Props) != def.Mark() {
		t.Fatalf("reset did not restore builtin+seeded: %+v", resetRec.Props)
	}

	// Simulate a future upgrade (record carries an older untouched seeded mark) -> SeedDefaults now syncs it again.
	olderProps := map[string]any{
		"key": "j", "mode": "normal", "action": def.Action, "when": "olderGuard",
		"label": def.Label, "args": def.Args, "priority": def.Priority, "enabled": true, "builtin": true,
	}
	olderProps["seeded"] = catalog.BindingMark(olderProps)
	if _, err := st.Patch(Automatic(ctx), ref, olderProps); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if rec, err := st.Get(ctx, ref); err != nil || rec.StringProp("when") != def.When || rec.StringProp("seeded") != def.Mark() {
		t.Fatalf("reset binding did not upgrade on subsequent SeedDefaults: %+v %v", rec.Props, err)
	}
}

func TestLegacyOrphanPageMinorModesRetireAndReferencedPreserve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Legacy orphan minor.page.prototypes (no builtin prop, non-automatic creation event,
	// no referencing binding, no page:prototypes) -> MUST be retired.
	protoRef := domain.Ref{Kind: "mode", ID: "minor.page.prototypes"}
	if _, err := st.Create(ctx, "mode", protoRef.ID, map[string]any{
		"title": "Prototypes Page Mode", "when": "page==prototypes", "enabled": true, "priority": 50,
	}); err != nil {
		t.Fatal(err)
	}
	// Sub-page orphan minor.page.pipelines_before.detail -> MUST also be retired.
	subOrphanRef := domain.Ref{Kind: "mode", ID: "minor.page.pipelines_before.detail"}
	if _, err := st.Create(ctx, "mode", subOrphanRef.ID, map[string]any{
		"title": "Old Pipelines Detail Mode", "when": "page==pipelines", "enabled": true, "priority": 50,
	}); err != nil {
		t.Fatal(err)
	}

	// 2a. Legacy minor.page.my_custom_page with matching page:my_custom_page -> MUST be preserved.
	if _, err := st.Create(ctx, "page", "my_custom_page", map[string]any{"title": "My Custom Page"}); err != nil {
		t.Fatal(err)
	}
	withPageRef := domain.Ref{Kind: "mode", ID: "minor.page.my_custom_page"}
	if _, err := st.Create(ctx, "mode", withPageRef.ID, map[string]any{
		"title": "My Custom Page Mode", "when": "page==my_custom_page", "enabled": true, "priority": 50,
	}); err != nil {
		t.Fatal(err)
	}

	// 2b. Legacy minor.page.my_custom_bound referenced by a binding -> MUST be preserved.
	withBindingRef := domain.Ref{Kind: "mode", ID: "minor.page.my_custom_bound"}
	if _, err := st.Create(ctx, "mode", withBindingRef.ID, map[string]any{
		"title": "My Custom Bound Mode", "when": "page==my_custom_bound", "enabled": true, "priority": 50,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "binding", "bind.user.custom_page_key", map[string]any{
		"key": "alt+9", "mode": withBindingRef.ID, "action": "mode.list", "label": "custom", "enabled": true, "builtin": false,
	}); err != nil {
		t.Fatal(err)
	}

	// 2c. Legacy minor.page.my_custom_explicit with explicit builtin=false -> MUST be preserved.
	explicitNonBuiltinRef := domain.Ref{Kind: "mode", ID: "minor.page.my_custom_explicit"}
	if _, err := st.Create(ctx, "mode", explicitNonBuiltinRef.ID, map[string]any{
		"title": "Explicit Custom Page Mode", "when": "page==my_custom_explicit", "enabled": true, "priority": 50, "builtin": false,
	}); err != nil {
		t.Fatal(err)
	}

	// 2d. String "false" enabled on a legacy built-in mode -> treated as disabled and preserved.
	strDisabledRef := domain.Ref{Kind: "mode", ID: "minor.trait.grid"}
	if _, err := st.Create(Automatic(ctx), "mode", strDisabledRef.ID, map[string]any{
		"title": "Disabled Grid", "when": "customDisabled", "enabled": "false", "priority": 40,
	}); err != nil {
		t.Fatal(err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Get(ctx, protoRef); !errors.Is(err, ErrNotFound) {
		t.Errorf("orphan legacy mode minor.page.prototypes was not retired: err=%v", err)
	}
	if _, err := st.Get(ctx, subOrphanRef); !errors.Is(err, ErrNotFound) {
		t.Errorf("orphan legacy sub-page mode minor.page.pipelines_before.detail was not retired: err=%v", err)
	}
	for _, kept := range []domain.Ref{withPageRef, withBindingRef, explicitNonBuiltinRef} {
		if _, err := st.Get(ctx, kept); err != nil {
			t.Errorf("expected custom page mode %s to be preserved, got err=%v", kept, err)
		}
	}
	if rec, err := st.Get(ctx, strDisabledRef); err != nil || rec.StringProp("when") != "customDisabled" {
		t.Errorf("string-disabled legacy mode was overwritten: %+v %v", rec.Props, err)
	}
}
