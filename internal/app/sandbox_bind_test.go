package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/sandbox"
)

func TestSandboxBindTwoStepPickerUpsertsAndReloadsKeymap(t *testing.T) {
	h := newUI(t)

	// Launch 2-step Mode -> Action picker for captured key "f14".
	h.a.openSandboxBindFlow("f14")
	scr1 := h.screen()
	for _, want := range []string{"Bind f14 (1/2)", "normal", "minor.pane.live"} {
		if !strings.Contains(scr1, want) {
			t.Fatalf("expected Step 1 Mode picker to contain %q:\n%s", want, scr1)
		}
	}

	// Step 1: filter & pick "minor.pane.live".
	h.text("minor.pane.live")
	pickFocused(h.a)

	// Step 2: Action picker from live Catalog.
	scr2 := h.screen()
	if !strings.Contains(scr2, "Bind f14 in minor.pane.live (2/2)") || !strings.Contains(scr2, "pane.detach") {
		t.Fatalf("expected Step 2 Action picker for minor.pane.live with pane.detach:\n%s", scr2)
	}
	h.text("pane.detach")
	pickFocused(h.a)

	// Verify first-class binding record persisted in SQLite.
	rec, err := h.st.Get(context.Background(), domain.Ref{Kind: "binding", ID: sandboxBindingID("minor.pane.live", "f14")})
	if err != nil {
		t.Fatalf("expected sandbox binding record in SQLite: %v", err)
	}
	if rec.StringProp("key") != "f14" || rec.StringProp("mode") != "minor.pane.live" ||
		rec.StringProp("action") != "pane.detach" || !rec.BoolProp("enabled") {
		t.Fatalf("unexpected persisted binding props: %#v", rec.Props)
	}

	// Verify status message matches contract.
	if got := h.a.ui.statusMsg; got != "Bound f14 in minor.pane.live -> pane.detach" {
		t.Fatalf("statusMsg = %q, want %q", got, "Bound f14 in minor.pane.live -> pane.detach")
	}

	// Verify live keymap resolver immediately reflects the new binding.
	res := h.a.keymap.Feed("f14", domain.Facts{
		MajorMode:  "terminal",
		MinorModes: []string{"minor.pane.live"},
		LiveAttach: true,
	})
	if !res.Matched || res.Binding.Action != "pane.detach" {
		t.Fatalf("expected live keymap to match f14 -> pane.detach immediately, got %+v", res)
	}
}

func TestSandboxBindRebindingSameModeAndKeyUpsertsInPlace(t *testing.T) {
	h := newUI(t)

	// First bind ctrl+shift+o in normal -> task.complete.
	h.a.openSandboxBindFlow("ctrl+shift+o")
	h.text("normal")
	pickFocused(h.a)
	h.text("task.complete")
	pickFocused(h.a)

	// Rebind same (mode, key) to ui.help.open.
	h.a.openSandboxBindFlow("ctrl+shift+o")
	h.text("normal")
	pickFocused(h.a)
	h.text("ui.help.open")
	pickFocused(h.a)

	// Should upsert in place (single binding record for this sandbox ID).
	id := sandboxBindingID("normal", "ctrl+shift+o")
	rec, err := h.st.Get(context.Background(), domain.Ref{Kind: "binding", ID: id})
	if err != nil {
		t.Fatalf("get rebind record: %v", err)
	}
	if rec.StringProp("action") != "ui.help.open" {
		t.Fatalf("expected action updated to ui.help.open, got %q", rec.StringProp("action"))
	}

	// Live keymap immediately resolves ctrl+shift+o in normal -> ui.help.open.
	res := h.a.keymap.Feed("ctrl+shift+o", domain.Facts{MajorMode: "normal"})
	if !res.Matched || res.Binding.Action != "ui.help.open" {
		t.Fatalf("expected rebind active immediately in keymap, got %+v", res)
	}
}

func TestSandboxBindDirectActionAndKeyEventConversion(t *testing.T) {
	h := newUI(t)

	// Direct action invocation with explicit key, mode, action.
	res, handled, err := h.a.handleSandboxAction(sandbox.BindAction, map[string]any{
		"key":    "insert",
		"mode":   "minor.task",
		"action": "task.complete",
	})
	if err != nil || !handled {
		t.Fatalf("handleSandboxAction returned handled=%v err=%v", handled, err)
	}
	if res.Message != "Bound insert in minor.task -> task.complete" {
		t.Fatalf("unexpected message: %q", res.Message)
	}
	match := h.a.keymap.Feed("insert", domain.Facts{
		MajorMode:   "normal",
		MinorModes:  []string{"minor.task"},
		FocusedKind: "task",
		HasFocus:    true,
	})
	if !match.Matched || match.Binding.Action != "task.complete" {
		t.Fatalf("expected insert in minor.task -> task.complete, got %+v", match)
	}

	// Verify raw keymap.Key -> sandbox.KeyEvent preserves Raw bytes & mouse metadata.
	f14 := keymap.DecodeKeys([]byte("\x1b[26~"))[0]
	ev := sandboxKeyEvent(f14)
	if ev.Name != "f14" || !slices.Equal(ev.Raw, []byte("\x1b[26~")) || ev.IsMouse {
		t.Fatalf("unexpected converted f14 event: %+v", ev)
	}

	click := keymap.MouseClick(10, 4)
	mev := sandboxKeyEvent(click)
	if !mev.IsMouse || mev.MouseKind != "press" || mev.MouseBtn != 0 || mev.MouseX != 10 || mev.MouseY != 4 {
		t.Fatalf("unexpected converted mouse event: %+v", mev)
	}

	// Collision-free deterministic binding IDs for case-sensitive & special keys.
	idLower := sandboxBindingID("normal", "g")
	idUpper := sandboxBindingID("normal", "G")
	idCSI := sandboxBindingID("normal", "csi:26~")
	if idLower == idUpper || idLower == idCSI || idUpper == idCSI {
		t.Fatalf("expected distinct sandbox binding IDs, got %q, %q, %q", idLower, idUpper, idCSI)
	}

	// Mode picker includes core modes + seeded store minor modes.
	items := sandboxModePickerItems(h.a.lib.loadSandboxModeRecords())
	ids := map[string]bool{}
	for _, it := range items {
		ids[it.ID] = true
	}
	for _, want := range []string{"normal", "insert", "terminal", "picker", "global", "minor.pane", "minor.pane.live", "minor.task", "minor.lane", "minor.pr"} {
		if !ids[want] {
			t.Errorf("mode picker missing %q", want)
		}
	}
}

func TestSandboxTabsAreClickableInCaptureMode(t *testing.T) {
	h := newUI(t)
	h.a.openSandboxPage()
	h.a.tell(pageSandbox, sandbox.StartCapture())
	h.screen()
	tab, ok := h.a.screen.FindHit("page", "sandbox_tab", "boxes", 1)
	if !ok {
		t.Fatal("no Key Boxes tab in Capture mode")
	}

	// A click elsewhere is captured like any key.
	h.a.HandleKeyForTest(keymap.MouseClick(tab.Rect.X, tab.Rect.Y+6))
	if f, _ := h.a.factsOf(pageSandbox); f.Extra["capturing"] != "true" {
		t.Fatalf("a click outside the tabs left Capture mode: %+v", f.Extra)
	}
	if scr := h.screen(); !strings.Contains(scr, "mouse:left") {
		t.Fatalf("a click outside the tabs was not recorded:\n%s", scr)
	}

	h.a.HandleKeyForTest(keymap.MouseClick(tab.Rect.X, tab.Rect.Y))
	if f, _ := h.a.factsOf(pageSandbox); f.Extra["capturing"] == "true" || f.Extra["keyboxGrid"] != "true" {
		t.Fatalf("a click on the Key Boxes tab did not open it: %+v", f.Extra)
	}
}

func TestSandboxOpensKeyBoxesByDefaultAndHonorsOptOut(t *testing.T) {
	h := newUI(t)

	// Default openSandboxPage() opens directly into Key Boxes card grid in browse mode.
	res, handled, err := h.a.handleSandboxAction("ui.sandbox.open", nil)
	if err != nil || !handled {
		t.Fatalf("ui.sandbox.open handled=%v err=%v", handled, err)
	}
	if !strings.Contains(res.Message, "Key Boxes") {
		t.Fatalf("expected Key Boxes status message, got %q", res.Message)
	}
	if f, _ := h.a.factsOf(pageSandbox); f.Extra["capturing"] == "true" || f.Extra["keyboxGrid"] != "true" {
		t.Fatalf("expected default openSandboxPage to open Key Boxes card grid, got %+v", f.Extra)
	}

	// Opt-out ui.sandbox_start_view = "capture" opens in live Capture mode.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: sandboxStartViewSetting}, "value", "capture"); err != nil {
		t.Fatalf("set %s: %v", sandboxStartViewSetting, err)
	}
	h.a.reloadCache()
	h.a.openSandboxPage()
	if f, _ := h.a.factsOf(pageSandbox); f.Extra["capturing"] != "true" {
		t.Fatalf("expected ui.sandbox_start_view=capture to open in Capture mode, got %+v", f.Extra)
	}

	// Key Boxes is discoverable in the Left Nav Rail (pageRows) and Page Picker (g p).
	foundRail := false
	for _, row := range h.a.pageRows() {
		if row.Kind == "builtin" && row.ID == string(pageSandbox) {
			foundRail = true
			break
		}
	}
	if !foundRail {
		t.Fatalf("expected sandbox (Key Boxes) in Left Nav Rail pageRows")
	}
	h.a.openPageJumpPicker()
	foundPicker := false
	for _, it := range h.a.filteredPickerItems() {
		if it.ID == "page:"+string(pageSandbox) {
			foundPicker = true
			break
		}
	}
	if !foundPicker {
		t.Fatalf("expected sandbox (Key Boxes) in Page Picker")
	}
}

func TestBindingRefPickersAndDashboardDefaultKey(t *testing.T) {
	h := newUI(t)

	// 1. Default keybinding g 0 resolves to ui.page.dashboard in normal mode.
	match := h.a.keymap.Feed("g 0", domain.Facts{MajorMode: "normal"})
	if !match.Matched || match.Binding.Action != "ui.page.dashboard" {
		t.Fatalf("expected g 0 in normal mode -> ui.page.dashboard, got %+v", match)
	}

	// 2. buildRefPickerItems("action") returns catalog actions including ui.page.dashboard -> Open Dashboard.
	actionItems := h.a.buildRefPickerItems("action")
	var dashItem bool
	for _, it := range actionItems {
		if it.ID == "ui.page.dashboard" {
			dashItem = true
			if it.Label != "Open Dashboard" || it.Badge != "ui" || !strings.Contains(it.Detail, "ui.page.dashboard") {
				t.Fatalf("unexpected dashboard action picker item: %+v", it)
			}
			break
		}
	}
	if !dashItem {
		t.Fatalf("expected ui.page.dashboard in buildRefPickerItems(\"action\") (%d items)", len(actionItems))
	}
	if got := h.a.lib.formRefLabel("action", "ui.page.dashboard"); got != "Open Dashboard (ui.page.dashboard)" {
		t.Fatalf("formRefLabel(action, ui.page.dashboard) = %q, want %q", got, "Open Dashboard (ui.page.dashboard)")
	}

	// 3. buildRefPickerItems("mode") returns both major (normal) and minor (minor.page.dashboard) modes.
	modeItems := h.a.buildRefPickerItems("mode")
	modeIDs := map[string]bool{}
	for _, it := range modeItems {
		modeIDs[it.ID] = true
	}
	for _, want := range []string{"normal", "insert", "minor.page.dashboard", "minor.task"} {
		if !modeIDs[want] {
			t.Errorf("buildRefPickerItems(\"mode\") missing %q", want)
		}
	}

	// 4. binding.bind action form exposes Action and Mode as PropRef fields targeting action/mode.
	h.a.actionForm("binding.bind", nil)
	fp, ok := h.a.over.activeFormPage()
	if !ok {
		t.Fatal("expected binding.bind form to be open")
	}
	byName := map[string]domain.PropertyType{}
	targetByName := map[string]string{}
	for _, fld := range fp.Fields() {
		byName[fld.Name] = fld.Type
		targetByName[fld.Name] = fld.TargetKind
	}
	if byName["action"] != domain.PropRef || targetByName["action"] != "action" {
		t.Fatalf("binding.bind action field = type:%s targetKind:%q, want ref/action", byName["action"], targetByName["action"])
	}
	if byName["mode"] != domain.PropRef || targetByName["mode"] != "mode" {
		t.Fatalf("binding.bind mode field = type:%s targetKind:%q, want ref/mode", byName["mode"], targetByName["mode"])
	}

	// 5. Executing binding.bind via Dispatcher resolves both ref params cleanly.
	if _, err := h.a.dispatcher.Execute(context.Background(), "binding.bind", map[string]any{
		"key":    "g =",
		"action": "ui.page.dashboard",
		"mode":   "normal",
	}); err != nil {
		t.Fatalf("dispatcher binding.bind with action/mode refs failed: %v", err)
	}
}

func TestSandboxBindTermKeyWarningsAndOptOut(t *testing.T) {
	h := newUI(t)

	// Direct sandbox bind of reserved super+w succeeds (non-blocking) and surfaces a warning.
	res, handled, err := h.a.handleSandboxAction(sandbox.BindAction, map[string]any{
		"key":    "super+w",
		"mode":   "normal",
		"action": "ui.help.open",
	})
	if err != nil || !handled {
		t.Fatalf("handleSandboxAction(super+w) handled=%v err=%v", handled, err)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "super+w") {
		t.Fatalf("expected termkey warning in Result.Warnings, got %q", res.Warnings)
	}
	if !strings.Contains(h.a.ui.statusMsg, "super+w") || !strings.Contains(h.a.ui.statusMsg, "Warning:") {
		t.Fatalf("expected TUI status notice to include warning, got %q", h.a.ui.statusMsg)
	}

	// Dispatcher binding.bind also forwards metaactions warnings into dispatch.Result.Warnings.
	dres, err := h.a.dispatcher.Execute(context.Background(), "binding.bind", map[string]any{
		"key":    "super+c",
		"mode":   "normal",
		"action": "ui.help.open",
	})
	if err != nil || len(dres.Warnings) == 0 || !strings.Contains(dres.Warnings[0], "super+c") {
		t.Fatalf("dispatcher binding.bind super+c: err=%v warnings=%q", err, dres.Warnings)
	}

	// Opt-out setting suppresses warnings on both sandbox bind and binding.bind.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.BindingsTermkeyWarningsSetting}, "value", false); err != nil {
		t.Fatalf("disable %s: %v", domain.BindingsTermkeyWarningsSetting, err)
	}
	h.a.reloadCache()
	offRes, handled, err := h.a.handleSandboxAction(sandbox.BindAction, map[string]any{
		"key":    "super+q",
		"mode":   "normal",
		"action": "ui.help.open",
	})
	if err != nil || !handled || len(offRes.Warnings) != 0 {
		t.Fatalf("expected opt-out sandbox bind to have 0 warnings, handled=%v err=%v warnings=%q", handled, err, offRes.Warnings)
	}
	offDisp, err := h.a.dispatcher.Execute(context.Background(), "binding.bind", map[string]any{
		"key":    "super+q",
		"mode":   "normal",
		"action": "ui.help.open",
	})
	if err != nil || len(offDisp.Warnings) != 0 {
		t.Fatalf("expected opt-out binding.bind to have 0 warnings, err=%v warnings=%q", err, offDisp.Warnings)
	}
}
