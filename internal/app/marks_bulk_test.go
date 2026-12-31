package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMarksBulkToggleAndPickerFlow(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	// Seeded Wave 4A settings exist with expected defaults.
	for id, want := range map[string]string{
		"ui.tasks_cmd_strip":       "focused",
		"ui.agents_side_dock":      "true",
		"ui.pane_safe_archive_sec": "10",
		"ui.bulk_marks_enabled":    "true",
	} {
		rec, err := h.st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			t.Fatalf("seeded setting %s missing: %v", id, err)
		}
		if got := rec.StringProp("value"); got != want {
			t.Fatalf("setting %s value = %q, want %q", id, got, want)
		}
	}

	if got := h.a.lib.markedSet().Count(); got != 0 {
		t.Fatalf("initial marked count = %d, want 0", got)
	}

	// Switch to Tasks so focusedRecord is a task, and toggleFocusedMark twice.
	h.a.switchPage(pageTasks)
	h.screen()

	rec, ok := h.a.focusedRecord()
	if !ok || rec.Ref().IsZero() {
		t.Fatal("expected focused record on Tasks page")
	}

	h.a.toggleFocusedMark()
	if got := h.a.lib.markedSet().Count(); got != 1 {
		t.Fatalf("marked count after toggleFocusedMark = %d, want 1", got)
	}
	const badge = "✓ 1 marked · g B bulk · g X clear"
	if scr := h.screen(); !strings.Contains(scr, badge) {
		t.Fatalf("the bottom bar does not say %q:\n%s", badge, scr)
	}
	requireRowMark(t, h, rec.Ref())

	// On the Data page the focused row of a starred record has only one free cell in its gutter.
	if _, err := h.st.Patch(ctx, rec.Ref(), map[string]any{"starred": true}); err != nil {
		t.Fatal(err)
	}
	h.focus(rec.Kind, rec.ID)
	h.screen()
	requireRowMark(t, h, rec.Ref())

	// Also mark a second record of another noun kind.
	doc, err := h.st.Create(ctx, "document", "doc-bulk-ui", map[string]any{"title": "Bulk UI Doc", "marked": true})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.a.lib.markedSet().Count(); got != 2 {
		t.Fatalf("marked count with 2 marked records = %d, want 2", got)
	}

	// Open Bulk Actions picker and verify all 8 actions appear.
	h.a.openBulkActionsPicker()
	scr := h.screen()
	for _, want := range []string{
		"Bulk Actions",
		"Add Tag",
		"Remove Tag",
		"Assign Task",
		"Set Status",
		"Star All",
		"Pin All",
		"Archive Marked",
		"Clear Marks",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("bulk actions picker missing %q:\n%s", want, scr)
		}
	}

	// Filter to "Star All" and press Enter -> stars both records and clears marks.
	h.text("Star All")
	pickFocused(h.a)
	waitAway(t, h.a)

	if got := h.a.lib.markedSet().Count(); got != 0 {
		t.Fatalf("marked count after Star All = %d, want 0", got)
	}
	for _, ref := range []domain.Ref{rec.Ref(), doc.Ref()} {
		updated, err := h.st.Get(ctx, ref)
		if err != nil {
			t.Fatalf("get %s: %v", ref, err)
		}
		if !updated.BoolProp("starred") {
			t.Fatalf("expected %s starred=true after Bulk Star All", ref)
		}
		if updated.BoolProp("marked") {
			t.Fatalf("expected %s marked=false after Bulk Star All", ref)
		}
	}

	// Opt-out via ui.bulk_marks_enabled=false prevents marking and picker opening.
	if _, err := h.st.Upsert(ctx, "setting", "ui.bulk_marks_enabled", map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	h.a.refreshCacheIfNeeded()
	h.a.toggleFocusedMark()
	if got := h.a.lib.markedSet().Count(); got != 0 {
		t.Fatalf("expected toggleFocusedMark to respect ui.bulk_marks_enabled=false, count=%d", got)
	}
}

// requireRowMark wants a ✓ in the left gutter of a line of the record that is on screen.
func requireRowMark(t *testing.T, h *uiHarness, ref domain.Ref) {
	t.Helper()
	for _, sl := range h.a.screen.RecordSlots() {
		for x := sl.Rect.X; sl.Record.Ref() == ref && x < sl.Rect.X+3; x++ {
			if h.a.screen.CellAt(x, sl.Rect.Y).Rune == '✓' {
				return
			}
		}
	}
	t.Fatalf("no ✓ in the gutter of %s:\n%s", ref, h.screen())
}

// waitAway waits for an action that runs in the background, and draws the frame that takes it in.
func waitAway(t *testing.T, a *App) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !a.calls.waiting(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the action has no outcome")
		}
	}
	a.RenderFrame(&bytes.Buffer{})
}

// The writer is held, as when another process has the database: what is archived is gone from the
// screen at once, and the keys go on.
func TestBulkArchiveIsShownBeforeItIsSaved(t *testing.T) {
	h, ctx := newUI(t), t.Context()
	h.a.savesLater = true
	for _, id := range []string{"lane-x", "lane-y"} {
		if _, err := h.st.Create(ctx, "lane", id, map[string]any{"title": id, "laneStatus": "done", "marked": true}); err != nil {
			t.Fatal(err)
		}
	}
	h.screen()
	hold := make(chan struct{})
	if _, err := h.st.Write(ctx, domain.Ref{Kind: "setting", ID: optimisticWritesSetting}, map[string]any{"note": "x"},
		func(context.Context) error { <-hold; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.a.runAction("bulk.archive", nil); err != nil {
		t.Fatal(err)
	}
	h.screen()
	if n := h.a.lib.markedSet().Count(); n != 0 {
		t.Errorf("%d are still marked on the screen", n)
	}
	if h.get("lane", "lane-x").BoolProp("archived") {
		t.Error("it was saved while the writer was held")
	}
	close(hold)
	h.a.savedFirst()
	for _, id := range []string{"lane-x", "lane-y"} {
		if rec := h.get("lane", id); !rec.BoolProp("archived") || rec.BoolProp("marked") {
			t.Errorf("%s is saved as %v", id, rec.Props)
		}
	}
}
