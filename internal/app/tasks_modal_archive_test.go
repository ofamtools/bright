package app

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
)

func TestTasksModalArchiveKeepsModalOpenAndClampsCursor(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 32, "First task", "Second task", "Third task")
	var sink bytes.Buffer

	// Open Tasks modal with `T`.
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("expected Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	a.RenderFrame(&sink)

	// Move to middle task ("Second task", index 1).
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	f, ok := a.modalFacts(overlayTasks)
	if !ok || !f.HasFocused || f.Focused.StringProp("title") != "Second task" {
		t.Fatalf("expected Second task focused, got %+v", f.Focused)
	}
	secondRef := f.Focused.Ref()

	// 1. Pressing `d` opens confirm dialog; cancelling with `n` returns to still-open Tasks modal.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm on d, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "n", Rune: 'n'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("cancelling archive confirm must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	if rec, err := a.store.Get(ctx, secondRef); err != nil || rec.BoolProp("archived") {
		t.Fatalf("Second task must remain active after cancel, got %+v err=%v", rec, err)
	}

	// Cancelling with `esc` also keeps Tasks modal open.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("esc on archive confirm must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}

	// 2. Confirming archive (`d` -> `y`) archives Second task, closes ONLY confirm dialog,
	// keeps Tasks modal open, and moves focus cleanly to the next task ("Third task").
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("archiving task inside Tasks modal must NOT close Tasks modal, got overlay=%q", a.ui.overlay)
	}
	archived, err := a.store.Get(ctx, secondRef)
	if err != nil || !archived.BoolProp("archived") {
		t.Fatalf("expected Second task archived, got %+v err=%v", archived, err)
	}
	f, ok = a.modalFacts(overlayTasks)
	if !ok || !f.HasFocused || f.Focused.StringProp("title") != "Third task" || f.Cursor.At != 1 {
		t.Fatalf("expected cursor on Third task (idx 1) after archiving Second task, got idx=%d title=%q", f.Cursor.At, f.Focused.StringProp("title"))
	}

	// 3. Archiving the LAST task ("Third task", index 1 of 2) keeps Tasks modal open
	// and clamps cursor safely to "First task" (index 0).
	thirdRef := f.Focused.Ref()
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("archiving last task must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	if rec, err := a.store.Get(ctx, thirdRef); err != nil || !rec.BoolProp("archived") {
		t.Fatalf("expected Third task archived, got %+v err=%v", rec, err)
	}
	f, ok = a.modalFacts(overlayTasks)
	if !ok || !f.HasFocused || f.Focused.StringProp("title") != "First task" || f.Cursor.At != 0 {
		t.Fatalf("expected cursor safely clamped to First task (idx 0), got idx=%d title=%q", f.Cursor.At, f.Focused.StringProp("title"))
	}

	// 4. Archiving the final remaining task keeps Tasks modal open cleanly on empty state.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("archiving final task must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(screenText(a), "No tasks yet") {
		t.Fatalf("expected empty Tasks modal message after archiving final task:\n%s", screenText(a))
	}

	// Explicit `esc` closes Tasks modal normally.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.tasksModalOpen() || a.ui.overlay != overlayNone {
		t.Fatalf("esc should close Tasks modal, got overlay=%q", a.ui.overlay)
	}
}

func TestTasksModalArchiveOptOutKeepsModalOpen(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 32, "Alpha", "Beta")
	if _, err := a.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.confirm_destructive"}, "value", false); err != nil {
		t.Fatalf("set confirm opt-out: %v", err)
	}
	a.refreshCacheIfNeeded()

	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'}) // focus Beta (index 1)
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})

	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("opt-out archive inside Tasks modal must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	f, ok := a.modalFacts(overlayTasks)
	if !ok || !f.HasFocused || f.Focused.StringProp("title") != "Alpha" || f.Cursor.At != 0 {
		t.Fatalf("expected cursor clamped to Alpha (idx 0), got idx=%d title=%q", f.Cursor.At, f.Focused.StringProp("title"))
	}
}

// A command list opened from the Tasks modal acts on the modal's task, not on the page behind it.
func TestCommandListsOverTasksModalKeepItsTask(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 32, "First task", "Second task")
	key := func(name string) {
		k := keymap.Key{Name: name}
		if len(name) == 1 {
			k.Rune = rune(name[0])
		}
		a.HandleKeyForTest(k)
	}
	a.switchPage(pageFeed)
	key("T")
	key("j")
	for name, list := range map[string]overlayKind{";": overlayActions, ":": overlayPalette} {
		key(name)
		if a.ui.currentOverlay() != list {
			t.Fatalf("%s: overlay = %q, want %q", name, a.ui.currentOverlay(), list)
		}
		if rec, ok := a.focusedRecord(); !ok || rec.Title() != "Second task" {
			t.Fatalf("%s: focused = %q, want the modal's task", name, rec.Title())
		}
		found := false
		for _, sp := range a.overlayActionsList(a.currentFacts()) {
			found = found || sp.ID == "task.move_up"
		}
		if !found {
			t.Fatalf("%s: the task's own actions are missing", name)
		}
		key("esc")
		key("esc")
		if !a.ui.tasksModalOpen() {
			t.Fatalf("%s: esc left overlay = %q, want the Tasks modal", name, a.ui.currentOverlay())
		}
	}

	// A command that opens another page takes the modal away.
	key(":")
	for _, r := range "today.open_page" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	idx := slices.IndexFunc(a.overlayActionsList(a.currentFacts()), func(sp catalog.ActionSpec) bool { return sp.ID == "today.open_page" })
	if idx < 0 {
		t.Fatal("today.open_page is not in the palette")
	}
	a.tellOpenModal(page.Select{Index: idx})
	pickFocused(a)
	if a.ui.currentPage() != pageToday || a.ui.hasOverlay() {
		t.Fatalf("page = %q, overlay = %q, want Today with no modal", a.ui.currentPage(), a.ui.currentOverlay())
	}

	// A list opened from a page afterwards does not bring the modal back.
	key(";")
	key("esc")
	key("esc")
	if a.ui.hasOverlay() {
		t.Fatalf("overlay = %q after esc, want none", a.ui.currentOverlay())
	}
}

func TestCountBeforeTaskMoveKey(t *testing.T) {
	for _, modal := range []bool{true, false} {
		a := newTasksModalTestApp(t, 120, 32, "First task", "Second task", "Third task", "Fourth task")
		facts := func() string { f, _ := a.hostedFacts(); return f.Focused.Title() }
		if modal {
			a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
			facts = func() string { f, _ := a.modalFacts(overlayTasks); return f.Focused.Title() }
		} else {
			a.switchPage(pageTasks)
		}
		if facts() != "First task" {
			t.Fatalf("modal=%v: focused = %q", modal, facts())
		}
		id, _ := a.focusedRecord()
		a.HandleKeyForTest(keymap.Key{Name: "2", Rune: '2'})
		a.HandleKeyForTest(keymap.Key{Name: "J", Rune: 'J'})
		rec, err := a.store.Get(context.Background(), id.Ref())
		if err != nil {
			t.Fatalf("modal=%v: get %s: %v", modal, id.ID, err)
		}
		if _, hasOrder := rec.Props["order"]; hasOrder {
			t.Fatalf("modal=%v: task should not persist an order prop: %+v", modal, rec.Props)
		}
		tree := a.ui.taskTreeRecords()
		gotIdx := -1
		for i, tk := range tree {
			if tk.ID == id.ID {
				gotIdx = i
				break
			}
		}
		if gotIdx != 2 {
			t.Fatalf("modal=%v: 2J placed %s at index %d, want 2", modal, id.ID, gotIdx)
		}
	}
}
