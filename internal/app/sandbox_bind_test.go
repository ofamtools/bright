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
