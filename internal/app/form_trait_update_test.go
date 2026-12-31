package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/o-tui/formnav"
)

func TestFormTraitMinorModeTabBacktabSubmitAndStrictEsc(t *testing.T) {
	h := newUI(t)
	h.a.createForm("task")
	h.wantForm()

	facts := h.a.currentFacts()
	if !facts.HasMinorMode("minor.trait.form") {
		t.Fatalf("create form missing minor.trait.form: %v", facts.MinorModes)
	}
	if facts.Extra["formActive"] != "true" {
		t.Fatalf("create form missing formActive=true guard: %v", facts.Extra)
	}
	fp, _ := formPage(h.a)
	if fp.FieldIndex() != 0 {
		t.Fatalf("create form must focus first field (0), got %d", fp.FieldIndex())
	}
	h.wantScreen("[ Create ]", "[ Cancel ]")

	// Enter insert mode on title, type text, press esc -> exits insert mode ONLY (form stays open!).
	h.press("i")
	h.text("Shift Enter Task")
	if !h.a.ui.isOverlayInsert() {
		t.Fatal("expected overlayInsert=true while typing in title")
	}
	h.press("esc")
	h.wantForm()
	if h.a.ui.isOverlayInsert() {
		t.Fatal("first esc in insert mode must exit to normal mode")
	}
	// Re-enter insert mode, type title, press tab -> saves title, exits insert mode, advances to field 1!
	h.press("i")
	h.text("Shift Enter Task")
	h.press("tab")
	h.wantForm()
	if h.a.ui.isOverlayInsert() || fp.FieldIndex() != 1 {
		t.Fatalf("tab from insert mode: insert=%v fieldIdx=%d, want false and 1", h.a.ui.isOverlayInsert(), fp.FieldIndex())
	}
	// backtab returns to field 0; another backtab wraps to [ Cancel ] action button!
	h.press("backtab")
	if fp.FieldIndex() != 0 {
		t.Fatalf("backtab returned to %d, want 0", fp.FieldIndex())
	}
	h.press("backtab")
	if act, ok := fp.FocusedAction(); !ok || act != formnav.ActionCancel {
		t.Fatalf("backtab wrap from field 0: action=%q ok=%v, want cancel", act, ok)
	}
	// backtab again focuses [ Create ]
	h.press("backtab")
	if act, ok := fp.FocusedAction(); !ok || act != formnav.ActionCreate {
		t.Fatalf("backtab from cancel: action=%q ok=%v, want create", act, ok)
	}
	// shift+enter in normal mode submits cleanly via minor.trait.form!
	h.press("shift+enter")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("shift+enter did not submit create form: overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	made := h.find("task", "title", "Shift Enter Task")
	if made.ID == "" {
		t.Fatal("expected task created via shift+enter submit")
	}

	// Verify second esc in normal mode closes the form cleanly.
	h.a.createForm("task")
	h.wantForm()
	h.press("esc")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("esc in normal mode must close form, got overlay=%q", h.a.ui.overlay)
	}
}

func TestFormUpdateConfirmAndDynamicSaveAsNew(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-01")
	orig := h.get("task", "task-01")
	origTitle := orig.Title()

	h.press("e")
	h.wantForm()
	fp, _ := formPage(h.a)
	if fp.FieldIndex() != 0 {
		t.Fatalf("edit form must focus first field (0), got %d", fp.FieldIndex())
	}
	scr := h.screen()
	if !strings.Contains(scr, "[ Update ]") || !strings.Contains(scr, "[ Cancel ]") {
		t.Fatalf("edit form missing [ Update ] / [ Cancel ]:\n%s", scr)
	}
	if strings.Contains(scr, "[ + Save as New ]") {
		t.Fatalf("[ + Save as New ] should not appear before title changes:\n%s", scr)
	}

	// Change title -> [ + Save as New ] appears immediately!
	h.fill(origTitle+" Revised", "title")
	h.wantScreen("[ Update ]", "[ + Save as New ]", "[ Cancel ]")
	// Original record in store is still 100% untouched!
	if got := h.get("task", "task-01").Title(); got != origTitle {
		t.Fatalf("original task was mutated before saving: got %q, want %q", got, origTitle)
	}

	// Revert title -> [ + Save as New ] disappears!
	h.fill(origTitle, "title")
	if scr := h.screen(); strings.Contains(scr, "[ + Save as New ]") {
		t.Fatalf("[ + Save as New ] must disappear after reverting title:\n%s", scr)
	}

	// Change title again and trigger [ Update ] via ctrl+s -> confirmation dialog appears!
	h.fill(origTitle+" Updated", "title")
	h.press("ctrl+s")
	if h.a.ui.overlay != overlayConfirm {
		t.Fatalf("expected confirmation dialog on [ Update ], got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	h.wantScreen("Update existing task")

	// Cancel confirmation -> returns to form WITHOUT losing edits, and store is still untouched!
	h.press("esc")
	h.wantForm()
	if got := h.value("title"); got != origTitle+" Updated" {
		t.Fatalf("cancel confirmation lost form edit: got %q", got)
	}
	if got := h.get("task", "task-01").Title(); got != origTitle {
		t.Fatalf("cancel confirmation mutated store: got %q, want %q", got, origTitle)
	}

	// Trigger [ Update ] again and confirm -> updates existing record in place!
	h.press("ctrl+s")
	if h.a.ui.overlay != overlayConfirm {
		t.Fatalf("expected confirmation dialog, got %q", h.a.ui.overlay)
	}
	h.press("y")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("confirming Update should close form, got %q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if got := h.get("task", "task-01").Title(); got != origTitle+" Updated" {
		t.Fatalf("confirmed Update did not persist: got %q", got)
	}

	// Now test [ + Save as New ] leaves original record 100% untouched!
	beforeCount := len(h.list("task"))
	h.focus("task", "task-01")
	h.press("e")
	h.wantForm()
	h.fill("Brand New Copy Task", "title")
	// Step to [ + Save as New ] via backtab (Cancel -> Save as New) and press enter!
	h.press("g", "g", "backtab", "backtab")
	fp, _ = formPage(h.a)
	if act, ok := fp.FocusedAction(); !ok || act != formnav.ActionSaveAsNew {
		t.Fatalf("expected focus on save_as_new, got %q %v", act, ok)
	}
	h.press("enter")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("[ + Save as New ] did not close form: overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if len(h.list("task")) != beforeCount+1 {
		t.Fatalf("task count = %d, want %d", len(h.list("task")), beforeCount+1)
	}
	if got := h.get("task", "task-01").Title(); got != origTitle+" Updated" {
		t.Fatalf("original task was modified by Save as New: got %q", got)
	}
	cloned := h.find("task", "title", "Brand New Copy Task")
	if cloned.ID == "task-01" {
		t.Fatal("Save as New must create a distinct record ID")
	}
}

func TestFormExWriteAndForceWriteAndOptOutGuard(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-01")
	orig := h.get("task", "task-01")
	origStatus := orig.StringProp("status")

	// 1. Non-title edit + :w -> rejected with status error, record NOT overwritten!
	h.press("e")
	h.wantForm()
	h.pick("rev", "review", "status")
	h.press(":", "w", "enter")
	h.wantForm()
	if !h.a.ui.statusIsErr || h.a.ui.statusMsg != form.SameTitleWriteError {
		t.Fatalf(":w same-title error = (%v, %q), want (true, %q)", h.a.ui.statusIsErr, h.a.ui.statusMsg, form.SameTitleWriteError)
	}
	if got := h.get("task", "task-01").StringProp("status"); got != origStatus {
		t.Fatalf(":w same-title must not overwrite store: got %q, want %q", got, origStatus)
	}

	// 2. :w! -> force-overwrites in place immediately with NO confirmation dialog!
	h.press(":", "w", "!", "enter")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf(":w! must overwrite immediately without confirmation, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if got := h.get("task", "task-01").StringProp("status"); got != "review" {
		t.Fatalf(":w! did not persist status=review, got %q", got)
	}

	// 3. Title changed + :w -> saves as new record, leaving original untouched!
	h.focus("task", "task-01")
	h.press("e")
	h.fill("Ex Write New Task", "title")
	h.press(":", "w", "enter")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf(":w with changed title should save as new and close, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if got := h.get("task", "task-01").Title(); got != orig.Title() {
		t.Fatalf(":w save-as-new mutated original: got %q, want %q", got, orig.Title())
	}
	if created := h.find("task", "title", "Ex Write New Task"); created.ID == "task-01" {
		t.Fatal(":w save-as-new must create a new task record")
	}

	// 4. Opt-out form.save_as_new_guard = false -> direct update on ctrl+s and :w with no confirmation or same-title rejection!
	h.setSetting(domain.FormSaveAsNewGuardSetting, false)
	h.focus("task", "task-01")
	h.press("e")
	h.pick("bloc", "blocked", "status")
	h.press("ctrl+s")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("guard=false ctrl+s must update directly without confirmation, got overlay=%q", h.a.ui.overlay)
	}
	if got := h.get("task", "task-01").StringProp("status"); got != "blocked" {
		t.Fatalf("guard=false ctrl+s status = %q, want blocked", got)
	}

	h.focus("task", "task-01")
	h.press("e")
	h.pick("done", "done", "status")
	h.press(":", "w", "enter")
	if h.a.ui.overlay != overlayNone || h.a.ui.statusIsErr {
		t.Fatalf("guard=false :w must update directly without same-title rejection: overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if got := h.get("task", "task-01").StringProp("status"); got != "done" {
		t.Fatalf("guard=false :w status = %q, want done", got)
	}
}

func TestFormSaveAsNewFromRefPickerAssignsNewRecord(t *testing.T) {
	h := newUI(t)
	var pickedID string
	items := h.a.taskPickerItems(false)
	origID := items[0].ID
	origTitle := h.get("task", origID).Title()

	h.a.openPicker("Pick a task", "", items, func(it picker.Item) { pickedID = it.ID })
	if h.a.ui.isOverlayInsert() {
		h.press("esc")
	}
	h.press("e")
	h.wantForm()
	h.fill("Cloned From Ref Picker", "title")
	h.press(":", "w", "enter")

	if h.a.ui.overlay != overlayNone {
		t.Fatalf("Save as New from Ref Picker should close and select new record, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	cloned := h.find("task", "title", "Cloned From Ref Picker")
	if pickedID != cloned.ID {
		t.Fatalf("Ref Picker selected %q, want newly created %q", pickedID, cloned.ID)
	}
	if got := h.get("task", origID).Title(); got != origTitle {
		t.Fatalf("original task %s was mutated: got %q, want %q", origID, got, origTitle)
	}
}
