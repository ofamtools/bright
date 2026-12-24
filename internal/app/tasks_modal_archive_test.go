package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
)

func TestTasksModalArchiveKeepsModalOpenAndClampsCursor(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 32, "First task", "Second task", "Third task")
	var sink bytes.Buffer

	// Open Tasks modal with `T`.
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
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
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("cancelling archive confirm must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	if rec, err := a.store.Get(ctx, secondRef); err != nil || rec.BoolProp("archived") {
		t.Fatalf("Second task must remain active after cancel, got %+v err=%v", rec, err)
	}

	// Cancelling with `esc` also keeps Tasks modal open.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("esc on archive confirm must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}

	// 2. Confirming archive (`d` -> `y`) archives Second task, closes ONLY confirm dialog,
	// keeps Tasks modal open, and moves focus cleanly to the next task ("Third task").
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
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
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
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
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("archiving final task must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(screenText(a), "No tasks yet") {
		t.Fatalf("expected empty Tasks modal message after archiving final task:\n%s", screenText(a))
	}

	// Explicit `esc` closes Tasks modal normally.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.tasksModalOpen() || a.ui.overlay != overlayNone {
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

	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("opt-out archive inside Tasks modal must keep Tasks modal open, got overlay=%q", a.ui.overlay)
	}
	f, ok := a.modalFacts(overlayTasks)
	if !ok || !f.HasFocused || f.Focused.StringProp("title") != "Alpha" || f.Cursor.At != 0 {
		t.Fatalf("expected cursor clamped to Alpha (idx 0), got idx=%d title=%q", f.Cursor.At, f.Focused.StringProp("title"))
	}
}
