package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/form"
)

func TestPasteModeSeededRecordAndSetting(t *testing.T) {
	u := newHub(t, 140, 40)
	ctx := context.Background()

	modeRec, err := u.a.store.Get(ctx, domain.Ref{Kind: "mode", ID: domain.PasteModeID})
	if err != nil {
		t.Fatalf("expected seeded mode:%s record: %v", domain.PasteModeID, err)
	}
	if !modeRec.BoolProp("enabled") || modeRec.StringProp("when") != "pasting==true" {
		t.Fatalf("unexpected mode:paste props: %+v", modeRec.Props)
	}

	settingRec, err := u.a.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.PasteModeSetting})
	if err != nil {
		t.Fatalf("expected seeded setting:%s record: %v", domain.PasteModeSetting, err)
	}
	if !settingRec.BoolProp("value") {
		t.Fatalf("expected setting:%s default true, got %+v", domain.PasteModeSetting, settingRec.Props)
	}
}

func TestPasteModeBracketedLifecycleInInputAndFormModals(t *testing.T) {
	u := newHub(t, 140, 40)
	u.shipTask()

	// 1. Normal mode: paste_start enters mode:paste, exposes Facts + PASTE badges; paste_end restores normal.
	u.press("paste_start")
	if !u.a.ui.inPasteMode() || u.a.ui.currentMajorMode() != domain.PasteModeID {
		t.Fatalf("expected active mode:paste, inPasteMode=%v majorMode=%q", u.a.ui.inPasteMode(), u.a.ui.currentMajorMode())
	}
	facts := u.a.currentFacts()
	if facts.MajorMode != domain.PasteModeID || !facts.HasMinorMode(domain.PasteModeID) || facts.Extra["pasting"] != "true" {
		t.Fatalf("mode:paste missing from Facts: major=%q minors=%v extra=%v", facts.MajorMode, facts.MinorModes, facts.Extra)
	}
	scr := u.screen()
	if !strings.Contains(u.bottom(), "PASTE") || !strings.Contains(chromeRowText(u.a.screen, 0, 140), "PASTE") {
		t.Fatalf("expected PASTE badge in top and bottom bars:\n%s", scr)
	}
	u.press("paste_end")
	if u.a.ui.inPasteMode() || u.a.ui.isPasting() || u.a.ui.currentMajorMode() != "normal" {
		t.Fatalf("paste_end must restore normal mode: inPaste=%v pasting=%v major=%q", u.a.ui.inPasteMode(), u.a.ui.isPasting(), u.a.ui.currentMajorMode())
	}
	if strings.Contains(u.bottom(), "PASTE") {
		t.Fatalf("PASTE badge must clear after paste_end: %q", u.bottom())
	}

	// 2. Input modal (! Run Shell Command): bracketed paste inserts newline & shows modal footer badge,
	// then paste_end restores prior mode so Enter submits cleanly.
	u.a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if u.a.ui.overlay != overlayInput {
		t.Fatalf("expected overlayInput, got %q", u.a.ui.overlay)
	}
	u.press("paste_start")
	u.text("echo one")
	u.press("enter")
	u.text("echo two")
	if u.a.ui.overlay != overlayInput {
		t.Fatalf("pasted Enter must not submit input modal")
	}
	if got := inputText(t, u.a); got != "echo one\necho two" {
		t.Fatalf("pasted input text = %q, want %q", got, "echo one\necho two")
	}
	modalScr := u.screen()
	modalFooterRow := chromeRowText(u.a.screen, u.a.ui.currentOverlayRect().Y+u.a.ui.currentOverlayRect().H-2, 140)
	if !strings.Contains(modalFooterRow, "PASTE") {
		t.Fatalf("expected PASTE badge in input modal footer row %q:\n%s", modalFooterRow, modalScr)
	}
	u.press("paste_end")
	if u.a.ui.isPasting() || u.a.ui.currentMajorMode() != "normal" {
		t.Fatalf("paste_end inside input modal did not clear paste mode: pasting=%v major=%q", u.a.ui.isPasting(), u.a.ui.currentMajorMode())
	}
	u.press("enter")
	if u.a.ui.overlay != overlayNone {
		t.Fatalf("Enter after paste_end must submit and close input modal, still open: overlay=%q text=%q", u.a.ui.overlay, inputText(t, u.a))
	}

	// 3. Form modal: bracketed paste inside text field inserts literal tab & newline, shows PASTE footer badge,
	// then paste_end restores prior mode so Enter saves the field cleanly.
	u.press("e")
	if u.a.ui.overlay != overlayForm {
		t.Fatalf("expected overlayForm, got %q", u.a.ui.overlay)
	}
	u.press("i")
	u.press("paste_start")
	u.text("alpha")
	u.press("tab")
	u.text("beta")
	u.press("enter")
	u.text("gamma")
	fp, ok := u.a.over.activeFormPage()
	if !ok || !fp.EditingText() {
		t.Fatalf("expected form field to stay in text editing during paste: ok=%v", ok)
	}
	if !strings.Contains(fp.EditText(), "alpha\tbeta\ngamma") {
		t.Fatalf("form edit text missing pasted tab/newline: %q", fp.EditText())
	}
	_ = u.screen()
	formFooterRow := chromeRowText(u.a.screen, u.a.ui.currentOverlayRect().Y+u.a.ui.currentOverlayRect().H-2, 140)
	if !strings.Contains(formFooterRow, "PASTE") {
		t.Fatalf("expected PASTE badge in form modal footer row: %q", formFooterRow)
	}
	u.press("paste_end")
	u.press("enter")
	if fp, ok := u.a.over.activeFormPage(); !ok || fp.EditingText() {
		t.Fatalf("Enter after paste_end must save form field and leave field insert mode: ok=%v editing=%v", ok, ok && fp.EditingText())
	}
}

func TestPasteModeEscAlwaysExits(t *testing.T) {
	u := newHub(t, 140, 40)

	// 1. Stuck bracketed paste in normal mode: Esc exits mode:paste cleanly.
	u.press("paste_start")
	if !u.a.ui.inPasteMode() {
		t.Fatal("expected mode:paste after paste_start")
	}
	u.press("esc")
	if u.a.ui.inPasteMode() || u.a.ui.isPasting() || u.a.ui.currentMajorMode() != "normal" {
		t.Fatalf("Esc must exit stuck paste mode: inPaste=%v pasting=%v major=%q", u.a.ui.inPasteMode(), u.a.ui.isPasting(), u.a.ui.currentMajorMode())
	}

	// 2. Stuck bracketed paste inside Input modal: first Esc exits mode:paste without closing modal,
	// leaving typed text intact so Enter submits cleanly.
	u.a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	u.press("paste_start")
	u.text("echo rescued")
	u.press("esc")
	if u.a.ui.inPasteMode() || u.a.ui.isPasting() {
		t.Fatal("Esc inside input modal must exit mode:paste")
	}
	if u.a.ui.overlay != overlayInput || inputText(t, u.a) != "echo rescued" {
		t.Fatalf("first Esc should keep input modal open with text intact: overlay=%q text=%q", u.a.ui.overlay, inputText(t, u.a))
	}
	u.press("enter")
	if u.a.ui.overlay != overlayNone {
		t.Fatalf("Enter after Esc exited mode:paste must submit modal: overlay=%q", u.a.ui.overlay)
	}
}

func TestPasteModeTimeoutExpiresBracketedNotManual(t *testing.T) {
	u := newHub(t, 140, 40)

	// 1. Bracketed paste expires after ui.paste_timeout_ms.
	u.press("paste_start")
	u.a.ui.pastingAt = time.Now().Add(-5 * time.Second)
	u.press("j")
	if u.a.ui.isPasting() || u.a.ui.inPasteMode() || u.a.ui.currentMajorMode() != "normal" {
		t.Fatalf("stale bracketed paste must expire after ui.paste_timeout_ms: pasting=%v major=%q", u.a.ui.isPasting(), u.a.ui.currentMajorMode())
	}

	// 2. Manual mode:paste must NOT be expired by ui.paste_timeout_ms.
	u.a.executeBoundAction("ui.paste_mode.toggle", map[string]any{"enabled": true})
	if !u.a.ui.inPasteMode() || !u.a.ui.isPasteManual() {
		t.Fatal("expected manual mode:paste active after ui.paste_mode.toggle")
	}
	u.a.ui.pastingAt = time.Now().Add(-10 * time.Second)
	u.press("j")
	if !u.a.ui.inPasteMode() || !u.a.ui.isPasteManual() {
		t.Fatal("ui.paste_timeout_ms must never cancel manual mode:paste")
	}
	u.press("esc")
	if u.a.ui.inPasteMode() {
		t.Fatal("Esc must exit manual mode:paste")
	}
}

func TestPasteModeManualToggleAndFormExSetPaste(t *testing.T) {
	u := newHub(t, 140, 40)
	u.shipTask()

	// 1. Manual toggle in normal mode shows PASTE (manual), sets Facts, and suppresses normal shortcuts.
	u.a.executeBoundAction("ui.paste_mode.toggle", nil)
	if !u.a.ui.inPasteMode() || u.a.ui.currentMajorMode() != domain.PasteModeID {
		t.Fatalf("expected manual mode:paste, major=%q", u.a.ui.currentMajorMode())
	}
	facts := u.a.currentFacts()
	if !facts.HasMinorMode(domain.PasteModeID) || facts.Extra["pasteSource"] != "manual" {
		t.Fatalf("expected mode:paste + pasteSource=manual in Facts: minors=%v extra=%v", facts.MinorModes, facts.Extra)
	}
	if !strings.Contains(u.bottom(), "PASTE (manual)") {
		t.Fatalf("expected PASTE (manual) badge in bottom bar: %q", u.bottom())
	}
	// Normal-mode shortcut `?` must NOT open Help while in manual paste mode.
	u.a.HandleKeyForTest(keymap.Key{Name: "?", Rune: '?'})
	if u.a.ui.overlay != overlayNone {
		t.Fatalf("normal-mode shortcut ? must not fire during manual mode:paste: overlay=%q", u.a.ui.overlay)
	}
	// Toggle off cleanly.
	u.a.executeBoundAction("ui.paste_mode.toggle", nil)
	if u.a.ui.inPasteMode() || u.a.ui.currentMajorMode() != "normal" {
		t.Fatalf("second ui.paste_mode.toggle must exit mode:paste: inPaste=%v major=%q", u.a.ui.inPasteMode(), u.a.ui.currentMajorMode())
	}

	// 2. Form modal :set paste and :set nopaste ex-commands.
	u.press("e")
	if u.a.ui.overlay != overlayForm {
		t.Fatalf("expected overlayForm, got %q", u.a.ui.overlay)
	}
	u.a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	u.text("set paste")
	u.press("enter")
	if !u.a.ui.inPasteMode() || !u.a.ui.isPasteManual() {
		t.Fatalf(":set paste in form modal must enable manual mode:paste: inPaste=%v manual=%v", u.a.ui.inPasteMode(), u.a.ui.isPasteManual())
	}
	// Edit field while manual paste mode is on: Enter inserts newline, Tab inserts tab.
	u.press("i")
	u.press("enter")
	u.text("extra")
	u.press("tab")
	u.text("col")
	if fp, ok := u.a.over.activeFormPage(); !ok || !fp.EditingText() || !strings.Contains(fp.EditText(), "\nextra\tcol") {
		var got string
		if fp != nil {
			got = fp.EditText()
		}
		t.Fatalf("manual paste in form field must insert raw newline and tab, got %q", got)
	}
	// First Esc exits mode:paste (stays in field editing); second Esc leaves field editing.
	u.press("esc")
	if u.a.ui.inPasteMode() {
		t.Fatal("first Esc must exit manual mode:paste in form modal")
	}
	// Re-enable via :set paste, then disable via :set nopaste to verify Enter executes ex commands even while pasting!
	u.press("esc")
	u.a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	u.text("set paste")
	u.press("enter")
	if !u.a.ui.inPasteMode() {
		t.Fatal("expected :set paste to re-enable mode:paste")
	}
	u.a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	u.text("set nopaste")
	u.press("enter")
	if u.a.ui.inPasteMode() {
		t.Fatal(":set nopaste in form modal must exit manual mode:paste")
	}
	if fp, ok := u.a.over.activeFormPage(); ok {
		var _ *form.Page = fp
	}
}

func TestPasteModeOptOutSetting(t *testing.T) {
	u := newHub(t, 140, 40)
	ctx := context.Background()

	if _, err := u.a.store.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.PasteModeSetting}, map[string]any{"value": false}); err != nil {
		t.Fatalf("patch %s=false: %v", domain.PasteModeSetting, err)
	}
	u.a.reloadCache()

	// Manual toggle must NOT activate mode:paste when opted out.
	u.a.executeBoundAction("ui.paste_mode.toggle", map[string]any{"enabled": true})
	if u.a.ui.inPasteMode() || u.a.ui.isPasting() {
		t.Fatalf("manual toggle must be ignored when ui.paste_mode=false: inPaste=%v pasting=%v", u.a.ui.inPasteMode(), u.a.ui.isPasting())
	}

	// Bracketed paste still buffers invisibly in Input modal without showing PASTE badge or mode:paste in Facts.
	u.a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	u.press("paste_start")
	if !u.a.ui.isPasting() {
		t.Fatal("legacy bracketed paste buffering must still be active when ui.paste_mode=false")
	}
	if u.a.ui.inPasteMode() || u.a.ui.currentMajorMode() == domain.PasteModeID {
		t.Fatalf("mode:paste must stay hidden when ui.paste_mode=false: inPaste=%v major=%q", u.a.ui.inPasteMode(), u.a.ui.currentMajorMode())
	}
	facts := u.a.currentFacts()
	if facts.HasMinorMode(domain.PasteModeID) || facts.Extra["pasting"] != "" {
		t.Fatalf("mode:paste must not appear in Facts when ui.paste_mode=false: minors=%v extra=%v", facts.MinorModes, facts.Extra)
	}
	u.text("line1")
	u.press("enter")
	u.text("line2")
	if got := inputText(t, u.a); got != "line1\nline2" {
		t.Fatalf("legacy bracketed paste text = %q, want %q", got, "line1\nline2")
	}
	scr := u.screen()
	if strings.Contains(u.bottom(), "PASTE") || strings.Contains(chromeRowText(u.a.screen, 0, 140), "PASTE") {
		t.Fatalf("PASTE badge must not appear when ui.paste_mode=false:\n%s", scr)
	}
	u.press("paste_end")
	u.press("enter")
	if u.a.ui.overlay != overlayNone {
		t.Fatalf("Enter after legacy paste_end must submit modal: overlay=%q", u.a.ui.overlay)
	}
}
