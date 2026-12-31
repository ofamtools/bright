package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func newDiffTestApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(140, 44)
	a.refreshCacheIfNeeded()
	return a, st
}

func TestRecordHistoryPerFieldDiffsAndUndoneFlag(t *testing.T) {
	ctx := store.ByUser(context.Background())
	_, st := newDiffTestApp(t)

	rec, err := st.Create(ctx, "task", "task-hist-1", map[string]any{
		"title":    "Initial Title",
		"status":   "todo",
		"priority": "p2",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Multi-field update (changes title, adds notes, changes priority)
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{
		"title":    "Second Title",
		"priority": "p0",
		"notes":    "First note",
	}); err != nil {
		t.Fatalf("patch 1: %v", err)
	}

	// Pure no-op update (same values) -> must be omitted from RecordHistory
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{
		"title": "Second Title",
	}); err != nil {
		t.Fatalf("noop patch: %v", err)
	}

	// Third update (status change + remove notes), then undo via Store.Undo
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{
		"status": "done",
		"notes":  nil,
	}); err != nil {
		t.Fatalf("patch 2: %v", err)
	}
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}

	hist, err := st.RecordHistory(ctx, rec.Ref(), 30)
	if err != nil {
		t.Fatalf("RecordHistory: %v", err)
	}
	// Expect 3 change sets: patch 2 (undone), patch 1, create (no-op skipped).
	if len(hist) != 3 {
		t.Fatalf("expected 3 change sets (no-op skipped), got %d: %+v", len(hist), hist)
	}

	// Newest: patch 2 (status changed, notes removed) and marked Undone: true
	latest := hist[0]
	if latest.EventKind != "record.updated" || !latest.Undone {
		t.Fatalf("expected latest change set to be undone record.updated, got kind=%s undone=%v", latest.EventKind, latest.Undone)
	}
	// The store stamps completedAt when the status becomes done.
	if len(latest.Changes) != 3 {
		t.Fatalf("expected 3 field changes in latest set, got %+v", latest.Changes)
	}
	if latest.Changes[0].Field != "completedAt" || !latest.Changes[0].Added {
		t.Fatalf("unexpected completedAt diff: %+v", latest.Changes[0])
	}
	if latest.Changes[1].Field != "notes" || !latest.Changes[1].Removed || latest.Changes[1].Before != "First note" || latest.Changes[1].After != nil {
		t.Fatalf("unexpected notes removal diff: %+v", latest.Changes[1])
	}
	if latest.Changes[2].Field != "status" || latest.Changes[2].Before != "todo" || latest.Changes[2].After != "done" {
		t.Fatalf("unexpected status diff: %+v", latest.Changes[2])
	}

	// Middle: patch 1 (notes added, priority changed, title changed) — sorted alphabetically
	mid := hist[1]
	if mid.Undone {
		t.Fatalf("expected middle change set Undone=false")
	}
	if len(mid.Changes) != 3 {
		t.Fatalf("expected 3 field changes in patch 1, got %+v", mid.Changes)
	}
	if mid.Changes[0].Field != "notes" || !mid.Changes[0].Added || mid.Changes[0].Before != nil || mid.Changes[0].After != "First note" {
		t.Fatalf("unexpected added notes diff: %+v", mid.Changes[0])
	}
	if mid.Changes[1].Field != "priority" || mid.Changes[1].Before != "p2" || mid.Changes[1].After != "p0" {
		t.Fatalf("unexpected priority diff: %+v", mid.Changes[1])
	}
	if mid.Changes[2].Field != "title" || mid.Changes[2].Before != "Initial Title" || mid.Changes[2].After != "Second Title" {
		t.Fatalf("unexpected title diff: %+v", mid.Changes[2])
	}

	// Oldest: record.created with Added: true props
	created := hist[2]
	if created.EventKind != "record.created" || created.Undone {
		t.Fatalf("expected oldest change set to be record.created (not undone), got %+v", created)
	}
	if len(created.Changes) == 0 {
		t.Fatalf("expected non-empty created field changes")
	}
	for _, fc := range created.Changes {
		if !fc.Added || fc.Before != nil {
			t.Fatalf("expected record.created change to have Added=true and Before=nil, got %+v", fc)
		}
	}
}

func TestUndoFieldChangeRevertsOnlyChosenField(t *testing.T) {
	ctx := context.Background()
	_, st := newDiffTestApp(t)

	rec, err := st.Create(ctx, "task", "task-single-undo", map[string]any{
		"title":    "Original",
		"status":   "todo",
		"priority": "p2",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Commit 1: change title + priority + add notes
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{
		"title":    "Renamed",
		"priority": "p0",
		"notes":    "Temporary note",
	}); err != nil {
		t.Fatalf("patch 1: %v", err)
	}

	// Commit 2: change status independently
	if _, err := st.SetProperty(ctx, rec.Ref(), "status", "in_progress"); err != nil {
		t.Fatalf("patch 2: %v", err)
	}

	hist, err := st.RecordHistory(ctx, rec.Ref(), 20)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	// hist[0] is commit 2 (status), hist[1] is commit 1 (notes, priority, title)
	commit1Seq := hist[1].Seq

	// Undo ONLY "title" from commit 1
	updated, err := st.UndoFieldChange(ctx, rec.Ref(), commit1Seq, "title")
	if err != nil {
		t.Fatalf("UndoFieldChange(title): %v", err)
	}
	if updated.StringProp("title") != "Original" {
		t.Fatalf("expected title reverted to Original, got %q", updated.StringProp("title"))
	}
	if updated.StringProp("priority") != "p0" {
		t.Fatalf("expected priority from same commit untouched (p0), got %q", updated.StringProp("priority"))
	}
	if updated.StringProp("status") != "in_progress" {
		t.Fatalf("expected status from later commit untouched (in_progress), got %q", updated.StringProp("status"))
	}
	if updated.StringProp("notes") != "Temporary note" {
		t.Fatalf("expected notes untouched, got %q", updated.StringProp("notes"))
	}

	// Undo ONLY "notes" (which was Added in commit 1) -> must remove/clear prop cleanly!
	updated, err = st.UndoFieldChange(ctx, rec.Ref(), commit1Seq, "notes")
	if err != nil {
		t.Fatalf("UndoFieldChange(notes): %v", err)
	}
	if _, exists := updated.Props["notes"]; exists {
		t.Fatalf("expected added prop 'notes' to be removed, still present: %v", updated.Props["notes"])
	}
	if updated.StringProp("priority") != "p0" || updated.StringProp("status") != "in_progress" {
		t.Fatalf("unexpected side effect on other fields: priority=%q status=%q", updated.StringProp("priority"), updated.StringProp("status"))
	}

	// Undo entire commit 1 -> reverts priority too, still preserves later commit's status!
	updated, err = st.UndoChangeSet(ctx, rec.Ref(), commit1Seq)
	if err != nil {
		t.Fatalf("UndoChangeSet: %v", err)
	}
	if updated.StringProp("priority") != "p2" {
		t.Fatalf("expected priority reverted to p2, got %q", updated.StringProp("priority"))
	}
	if updated.StringProp("status") != "in_progress" {
		t.Fatalf("expected later commit status preserved (in_progress), got %q", updated.StringProp("status"))
	}
}

func TestShowPageChangeHistoryAndDiffPageWorkflow(t *testing.T) {
	ctx := context.Background()
	a, st := newDiffTestApp(t)

	rec, err := st.Create(ctx, "task", "task-diff-ui", map[string]any{
		"title":    "Alpha",
		"status":   "todo",
		"priority": "p2",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Multi-field change set: priority p2->p0, title Alpha->Beta
	if _, err := st.Patch(ctx, rec.Ref(), map[string]any{
		"title":    "Beta",
		"priority": "p0",
	}); err != nil {
		t.Fatalf("patch 1: %v", err)
	}
	// Separate later change set: status todo->in_progress
	if _, err := st.SetProperty(ctx, rec.Ref(), "status", "in_progress"); err != nil {
		t.Fatalf("patch 2: %v", err)
	}

	// Open Show page and verify CHANGE HISTORY section renders with change set links
	a.refreshCacheIfNeeded()
	a.openRecordShow(rec.Ref())
	var buf bytes.Buffer
	a.RenderFrame(&buf)
	showFrame := buf.String()
	if !strings.Contains(showFrame, "CHANGE HISTORY / UNDO SETS") {
		t.Fatalf("expected Show page to render CHANGE HISTORY section")
	}

	hist, err := st.RecordHistory(ctx, rec.Ref(), 30)
	if err != nil {
		t.Fatalf("RecordHistory: %v", err)
	}
	f, _ := a.factsOf(pageShow)
	multiRow := -1
	var multiSeq int64
	for i, cs := range hist {
		if len(cs.Changes) == 2 {
			multiRow = f.Cursor.Size - len(hist) + i
			multiSeq = cs.Seq
			break
		}
	}
	if multiRow < 0 {
		t.Fatalf("expected multi-field change set row in Show page items, got %d items", f.Cursor.Size)
	}
	if !strings.Contains(showFrame, fmt.Sprintf("#%d", multiSeq)) {
		t.Fatalf("expected Show page frame to contain change set #%d", multiSeq)
	}

	// Press Enter on the change set row -> opens dedicated Diff Page!
	a.tell(pageShow, page.Select{Index: multiRow})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.page != pageDiff {
		t.Fatalf("expected Enter on change set row to open pageDiff, got %s", a.ui.page)
	}
	if f, _ := a.hostedFacts(); f.Badge.Text != fmt.Sprintf("↺ DIFF #%d", multiSeq) {
		t.Fatalf("expected diff page active seq #%d, got %q", multiSeq, f.Badge.Text)
	}

	// Render Diff Page and verify header, per-field diffs, and action hints
	a.screen.BeginFrame(a.ui.cache.palette.Bg)
	a.drawHostedPage(render.Rect{X: 0, Y: 1, W: 140, H: 40}, a.ui.cache.palette)
	buf.Reset()
	_, _, _ = a.screen.Flush(&buf)
	diffFrame := buf.String()
	for _, want := range []string{
		fmt.Sprintf("DIFF · Change Set #%d", multiSeq),
		"priority",
		"- old: p2",
		"+ new: p0",
		"title",
		"- old: Alpha",
		"+ new: Beta",
		"undo field",
		"edit old",
	} {
		if !strings.Contains(diffFrame, want) {
			t.Fatalf("expected Diff page frame to contain %q", want)
		}
	}

	// 1. Pressing `u` on first selected field (`priority`) reverts ONLY priority -> p2
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	cur, err := st.Get(ctx, rec.Ref())
	if err != nil {
		t.Fatalf("get after u: %v", err)
	}
	if cur.StringProp("priority") != "p2" {
		t.Fatalf("expected priority reverted to p2 after pressing u, got %q", cur.StringProp("priority"))
	}
	if cur.StringProp("title") != "Beta" || cur.StringProp("status") != "in_progress" {
		t.Fatalf("expected other fields untouched after single-field undo, got title=%q status=%q", cur.StringProp("title"), cur.StringProp("status"))
	}

	// 2. Move down with `j` to `title` and press `e` -> opens overlayForm pre-populated with OLD ("Alpha")!
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	fp, ok := formPage(a)
	if a.ui.overlay != overlayForm || !ok || !fp.IsDraft() {
		t.Fatalf("expected e on pageDiff to open draft overlayForm, got overlay=%s form=%v draft=%v", a.ui.overlay, ok, ok && fp.IsDraft())
	}
	focusedField := fp.Fields()[fp.FieldIndex()]
	if focusedField.Name != "title" {
		t.Fatalf("expected form focused on 'title', got %q", focusedField.Name)
	}
	if domain.FormatValue(focusedField.Value) != "Alpha" {
		t.Fatalf("expected form field pre-populated with OLD value 'Alpha', got %q", domain.FormatValue(focusedField.Value))
	}

	// Enter text edit mode, tweak "Alpha" -> "Alpha Tweaked", commit field, then submit with ctrl+s!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !fp.EditingText() || fp.EditText() != "Alpha" {
		t.Fatalf("expected editingText=true with editBuf='Alpha', got editing=%v buf=%q", fp.EditingText(), fp.EditText())
	}
	for _, r := range " Tweaked" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	// Before submitting, store must STILL have "Beta" (draft has not been applied yet!)
	beforeSubmit, _ := st.Get(ctx, rec.Ref())
	if beforeSubmit.StringProp("title") != "Beta" {
		t.Fatalf("expected store unchanged before draft submit, got %q", beforeSubmit.StringProp("title"))
	}

	// Submit the tweaked old value as a brand-new change with ctrl+s!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected overlayForm to close after ctrl+s submit, got %s (status=%q)", a.ui.overlay, a.ui.statusMsg)
	}
	afterSubmit, _ := st.Get(ctx, rec.Ref())
	if afterSubmit.StringProp("title") != "Alpha Tweaked" {
		t.Fatalf("expected tweaked old value 'Alpha Tweaked' applied as new change, got %q", afterSubmit.StringProp("title"))
	}
	if afterSubmit.StringProp("status") != "in_progress" || afterSubmit.StringProp("priority") != "p2" {
		t.Fatalf("expected unrelated fields preserved, got status=%q priority=%q", afterSubmit.StringProp("status"), afterSubmit.StringProp("priority"))
	}

	// Verify the tweaked edit was recorded as a fresh change set in RecordHistory!
	histAfter, err := st.RecordHistory(ctx, rec.Ref(), 10)
	if err != nil {
		t.Fatalf("RecordHistory after submit: %v", err)
	}
	if len(histAfter) == 0 || len(histAfter[0].Changes) != 1 || histAfter[0].Changes[0].Field != "title" ||
		histAfter[0].Changes[0].Before != "Beta" || histAfter[0].Changes[0].After != "Alpha Tweaked" {
		t.Fatalf("expected newest history entry to record Beta -> Alpha Tweaked, got %+v", histAfter[0])
	}

	// 3. Pressing `E` opens form pre-populated with ALL old values from the change set; `esc` cancels cleanly.
	a.HandleKeyForTest(keymap.Key{Name: "E", Rune: 'E'})
	fp, ok = formPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected E to open overlayForm")
	}
	valByField := map[string]string{}
	for _, fld := range fp.Fields() {
		valByField[fld.Name] = domain.FormatValue(fld.Value)
	}
	if valByField["title"] != "Alpha" || valByField["priority"] != "p2" {
		t.Fatalf("expected E to pre-fill all old values (title=Alpha, priority=p2), got title=%q priority=%q", valByField["title"], valByField["priority"])
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected esc to cancel draft form")
	}

	// 4. Pressing `esc` on pageDiff returns cleanly back to pageShow!
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.page != pageShow || a.showRef() != rec.Ref() {
		t.Fatalf("expected esc on pageDiff to return to pageShow for %s, got page=%s ref=%s", rec.Ref(), a.ui.page, a.showRef())
	}
}

func TestDiffUndoAllAndFailedUndo(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()
	rec, err := h.st.Create(ctx, "task", "task-diff-undo", map[string]any{"title": "Alpha", "priority": "p2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Patch(ctx, rec.Ref(), map[string]any{"title": "Beta", "priority": "p0"}); err != nil {
		t.Fatal(err)
	}
	hist, err := h.st.RecordHistory(ctx, rec.Ref(), 1)
	if err != nil || len(hist) != 1 {
		t.Fatalf("history = %v, %v", hist, err)
	}
	h.a.openRecordShow(rec.Ref())
	h.a.openDiffPage(hist[0])
	h.press("U")
	if got := h.get("task", rec.ID); got.StringProp("title") != "Alpha" || got.StringProp("priority") != "p2" {
		t.Fatalf("U must revert every field, got %v", got.Props)
	}
	if h.a.ui.statusIsErr || !strings.Contains(h.a.ui.statusMsg, "Undid change set #") {
		t.Fatalf("status after U = %q", h.a.ui.statusMsg)
	}

	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"u", "U"} {
		h.a.ui.setStatus("", false)
		h.press(key)
		if !h.a.ui.statusIsErr || h.a.ui.statusMsg == "" || h.a.ui.page != pageDiff {
			t.Fatalf("a failed %s must report an error and stay on Diff, got %q on %s", key, h.a.ui.statusMsg, h.a.ui.page)
		}
	}
}
