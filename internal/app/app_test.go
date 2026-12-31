package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestAppAllSevenPagesOverlaysAndZeroLagPerf(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_ = store.SeedDemo(ctx, st)

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)

	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
		Demo:       false,
	})
	a.SetSize(200, 56)

	var out bytes.Buffer
	// Cycle through all 7 pages using `]` and verify every page renders cleanly.
	for i := 0; i < 7; i++ {
		out.Reset()
		a.RenderFrame(&out)
		if out.Len() == 0 {
			t.Fatalf("empty output on page %d", i)
		}
		if !strings.Contains(out.String(), "\x1b[?2026h") {
			t.Fatalf("missing synchronized output marker on page %d", i)
		}
		a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	}

	// Open command palette `:`, verify 2-step Esc (INSERT -> NORMAL -> j/k works -> Esc closes)
	a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	out.Reset()
	a.RenderFrame(&out)
	if !strings.Contains(out.String(), "Command Palette") {
		t.Fatalf("expected Command Palette overlay rendered")
	}
	// First Esc switches INSERT -> NORMAL without closing the modal
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayPalette || a.ui.overlayInsert {
		t.Fatalf("first esc should enter NORMAL inside modal, got overlay=%s insert=%v", a.ui.overlay, a.ui.overlayInsert)
	}
	// Now j moves down inside the modal without typing into the filter!
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	if f, ok := a.dialogFacts(); !ok || f.Cursor.At != 1 || f.EditText != "" {
		t.Fatalf("j in modal NORMAL should move selection (idx=%d buf=%q ok=%v)", f.Cursor.At, f.EditText, ok)
	}
	// Second Esc closes the modal
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("second esc should close modal, got %s", a.ui.overlay)
	}

	// Toggle Tasks modal `T` and render
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	out.Reset()
	a.RenderFrame(&out)
	if !strings.Contains(out.String(), "TASKS · FOCUSED") {
		t.Fatalf("expected focused Tasks modal rendered")
	}
	if !a.tasksModalOpen() {
		t.Fatalf("expected Tasks modal to open on T, got overlay=%s", a.ui.overlay)
	}
	// Close modal cleanly before running Focus-page benchmark
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if a.tasksModalOpen() {
		t.Fatalf("expected second T to close Tasks modal")
	}

	// Benchmark steady-state incremental dashboard render budget at 200x56.
	// Enforce strict <5ms when MABUCHII_STRICT_PERF=1; allow scheduler headroom under parallel test load.
	budget := 25 * time.Millisecond
	if os.Getenv("MABUCHII_STRICT_PERF") == "1" {
		budget = 5 * time.Millisecond
	}
	const frames = 60
	avg := time.Hour
	for range 3 {
		start := time.Now()
		for i := 0; i < frames; i++ {
			out.Reset()
			a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
			a.RenderFrame(&out)
		}
		avg = min(avg, time.Since(start)/frames)
	}
	if avg > budget {
		t.Fatalf("average dashboard frame too slow: %v (want <%v)", avg, budget)
	}
}

func TestAppVimMotionsAndReadlineInsert(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_ = store.SeedDemo(ctx, st)

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 48)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	focusCursor := func() page.Cursor {
		f, _ := a.factsOf(pageFocus)
		return f.Cursor
	}

	// Vim count motion: 3j moves cursor down 3 items on Focus page
	a.HandleKeyForTest(keymap.Key{Name: "3", Rune: '3'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	if got := focusCursor(); got.At != 3 {
		t.Fatalf("3j expected the cursor at 3, got %d", got.At)
	}

	// G jumps to bottom, g g jumps to top
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	if got := focusCursor(); got.At != got.Size-1 {
		t.Fatalf("G expected bottom, got %d", got.At)
	}
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	if got := focusCursor(); got.At != 0 {
		t.Fatalf("gg expected top=0, got %d", got.At)
	}

	// Jump to Feed with `g 3` (position 2 is By pane)
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "3", Rune: '3'})
	if a.ui.page != pageFeed {
		t.Fatalf("g 3 expected pageFeed, got %s", a.ui.page)
	}

	// Enter INSERT mode (`i`), type text, use Readline (`ctrl+a`, `alt+f`, `ctrl+k`, `ctrl+y`, `ctrl+w`)
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	for _, r := range "ship fast terminal" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+w"})
	if got := a.composer.Text(); got != "ship fast " {
		t.Fatalf("Readline ctrl+w got %q", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+y"})
	if got := a.composer.Text(); got != "ship fast terminal" {
		t.Fatalf("Readline ctrl+y got %q", got)
	}

	// Escape back to NORMAL mode and use Vim word motions (`0`, `w`, `C`)
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.majorMode != "normal" {
		t.Fatalf("expected normal mode after esc, got %s", a.ui.majorMode)
	}
	a.HandleKeyForTest(keymap.Key{Name: "0", Rune: '0'})
	a.HandleKeyForTest(keymap.Key{Name: "w", Rune: 'w'})
	a.HandleKeyForTest(keymap.Key{Name: "C", Rune: 'C'})
	if a.ui.majorMode != "insert" || a.composer.Text() != "ship " {
		t.Fatalf("Vim 0 w C failed: mode=%s buf=%q", a.ui.majorMode, a.composer.Text())
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// Expand focused Feed card with space -> opens 70%x70% card modal; space collapses it cleanly
	rec, ok := a.focusedRecord()
	if !ok {
		t.Fatal("expected focused turn on Feed")
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayCard || a.feedFacts().Extra["expanded"] != "true" {
		t.Fatalf("expected turn %s expanded in card modal after space, overlay=%s", rec.ID, a.ui.overlay)
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "space collapse") {
		t.Fatalf("expected expanded card hint in rendered Feed modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected space to collapse card modal, got overlay=%s", a.ui.overlay)
	}

	// Open fuzzy Task Picker on Feed via `K`, type "outliner", hit enter -> selects task-08!
	a.HandleKeyForTest(keymap.Key{Name: "K", Rune: 'K'})
	if a.ui.overlay != overlayPicker || !a.ui.overlayInsert {
		t.Fatalf("expected fuzzy task picker open in INSERT mode")
	}
	for _, r := range "outliner" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.overlay != overlayNone || a.composer.Task() != "task-08" {
		t.Fatalf("expected task-08 picked via autocomplete, got overlay=%s taskID=%q", a.ui.overlay, a.composer.Task())
	}
}

func TestTasksDrawerFocusAndOutlinerEditing(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_, _ = st.Create(ctx, "task", "t1", map[string]any{"title": "Alpha", "status": "todo", "level": 1, "order": 10})
	_, _ = st.Create(ctx, "task", "t2", map[string]any{"title": "Beta", "status": "todo", "level": 1, "order": 20})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 48)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// 1. Opening Tasks modal with T immediately opens overlayTasks with focus trapped
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("expected Tasks modal open, got overlay=%s", a.ui.overlay)
	}

	// 2. Modal traps focus (`]` does not switch pages) and `esc` closes it; `T` reopens
	startPage := a.ui.page
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	if a.ui.page != startPage || !a.tasksModalOpen() {
		t.Fatalf("expected Tasks modal to trap focus, page=%s overlay=%s", a.ui.page, a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected esc in Tasks modal NORMAL mode to close modal, got %s", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.tasksModalOpen() {
		t.Fatalf("expected T to reopen Tasks modal")
	}

	// 3. `o` inserts new blank task BELOW Alpha (idx 0 -> idx 1) in INSERT mode
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if !a.tasksEditing() || a.ui.majorMode != "insert" || a.taskCursorIdx() != 1 {
		t.Fatalf("o failed: editing=%v mode=%s idx=%d", a.tasksEditing(), a.ui.majorMode, a.taskCursorIdx())
	}
	for _, r := range "Inserted" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}

	// 4. `enter` in INSERT mode commits "Inserted" and creates another blank task below (idx 2)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !a.tasksEditing() || a.taskCursorIdx() != 2 || len(a.ui.cache.tasks) != 4 {
		t.Fatalf("enter in insert failed: editing=%v idx=%d count=%d", a.tasksEditing(), a.taskCursorIdx(), len(a.ui.cache.tasks))
	}

	// 5. `enter` on a blank task keeps it as a spacer and opens a trailing blank below (idx 3);
	// `esc` on that trailing newly created blank trims only the trailing blank while keeping the
	// Tasks modal open and preserving the kept blank spacer at idx 2.
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !a.tasksEditing() || a.taskCursorIdx() != 3 || len(a.ui.cache.tasks) != 5 {
		t.Fatalf("enter on blank spacer failed: editing=%v idx=%d count=%d", a.tasksEditing(), a.taskCursorIdx(), len(a.ui.cache.tasks))
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.tasksEditing() || a.ui.majorMode != "normal" || !a.tasksModalOpen() || a.ui.overlayInsert {
		t.Fatalf("esc should exit insert mode while keeping Tasks modal open: editing=%v mode=%s overlay=%s overlayInsert=%v", a.tasksEditing(), a.ui.majorMode, a.ui.overlay, a.ui.overlayInsert)
	}
	if len(a.ui.cache.tasks) != 4 || a.taskCursorIdx() != 2 || a.ui.cache.tasks[2].StringProp("title") != "" {
		t.Fatalf("esc must trim trailing blank and preserve kept spacer, got count=%d idx=%d title=%q", len(a.ui.cache.tasks), a.taskCursorIdx(), a.ui.cache.tasks[2].StringProp("title"))
	}

	// 6. Re-enter INSERT on the kept blank spacer and press `backspace` -> deletes blank task & jumps to end of previous ("Inserted")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: "backspace"})
	if f := a.tasksFacts(); !a.tasksEditing() || a.taskCursorIdx() != 1 || f.Extra["editText"] != "Inserted" || f.Caret != len("Inserted") {
		t.Fatalf("backspace merge failed: idx=%d buf=%q cur=%d", a.taskCursorIdx(), f.Extra["editText"], f.Caret)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 7. `O` inserts a new blank task in the SAME spot (idx 1); immediate `esc` cancels/trims it,
	// while typing and pressing `esc` commits it at idx 1 and pushes "Inserted" down to idx 2.
	a.HandleKeyForTest(keymap.Key{Name: "O", Rune: 'O'})
	if !a.tasksEditing() || a.taskCursorIdx() != 1 {
		t.Fatalf("O failed: editing=%v idx=%d", a.tasksEditing(), a.taskCursorIdx())
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if len(a.ui.cache.tasks) != 3 || a.taskCursorIdx() != 1 || a.ui.cache.tasks[1].StringProp("title") != "Inserted" {
		t.Fatalf("esc after empty O should trim blank and keep Inserted at idx 1: count=%d idx=%d [1]=%q", len(a.ui.cache.tasks), a.taskCursorIdx(), a.ui.cache.tasks[1].StringProp("title"))
	}
	a.HandleKeyForTest(keymap.Key{Name: "O", Rune: 'O'})
	if !a.tasksEditing() || a.taskCursorIdx() != 1 {
		t.Fatalf("second O failed: editing=%v idx=%d", a.tasksEditing(), a.taskCursorIdx())
	}
	for _, r := range "Above" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.cache.tasks[1].StringProp("title") != "Above" || a.ui.cache.tasks[2].StringProp("title") != "Inserted" {
		t.Fatalf("O did not push current task down: [1]=%q [2]=%q", a.ui.cache.tasks[1].StringProp("title"), a.ui.cache.tasks[2].StringProp("title"))
	}
}

func TestTaskRunPipelineOpensReusablePicker(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_, _ = st.Create(ctx, "task", "t-only", map[string]any{"title": "Any normal task", "status": "todo", "level": 1, "order": 10})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 48)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Open Tasks Drawer (focused on t-only) and press `r` -> opens reusable pipeline picker with 7-step pipeline!
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if a.ui.overlay != overlayPicker || !a.dialogOpen() {
		t.Fatalf("expected r on task to open pipeline picker, got overlay=%s status=%q", a.ui.overlay, a.ui.statusMsg)
	}
	found7Step := false
	for _, it := range pickerItems(a) {
		if it.ID == "pipe-tdd-7step" {
			found7Step = true
			break
		}
	}
	if !found7Step {
		t.Fatalf("expected default reusable pipe-tdd-7step in picker, got %+v", pickerItems(a))
	}
}

func TestPromptNeverLostDraftUndoPasteAndHistory(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Switch to Feed (Focus -> By pane -> Feed) and enter INSERT mode
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})

	// 1. Bracketed paste with newlines must NOT submit prematurely!
	a.HandleKeyForTest(keymap.Key{Name: "paste_start"})
	for _, r := range "line one" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	for _, r := range "line two" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "paste_end"})
	if a.ui.majorMode != "insert" || a.composer.Text() != "line one\nline two" {
		t.Fatalf("bracketed paste broke prompt: mode=%s buf=%q", a.ui.majorMode, a.composer.Text())
	}

	// 2. Accidental ctrl+u in INSERT kills only the current line (preserving prior lines) and is recoverable with ctrl+_ undo
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	if a.composer.Text() != "line one\n" {
		t.Fatalf("expected ctrl+u to clear current line before undo, got %q", a.composer.Text())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+_"})
	if a.composer.Text() != "line one\nline two" {
		t.Fatalf("ctrl+_ undo failed to restore prompt: %q", a.composer.Text())
	}

	// 3. Accidental D in NORMAL mode is recoverable with u
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "0", Rune: '0'})
	a.HandleKeyForTest(keymap.Key{Name: "D", Rune: 'D'})
	if a.composer.Text() != "" {
		t.Fatalf("expected D to delete prompt before undo, got %q", a.composer.Text())
	}
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.composer.Text() != "line one\nline two" {
		t.Fatalf("Vim u undo failed to restore prompt: %q", a.composer.Text())
	}

	// 4. Failed send to a dead/stale target pane MUST KEEP prompt intact!
	a.composer.SetTarget("pane-dead-999")
	a.HandleKeyForTest(keymap.Key{Name: "A", Rune: 'A'})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.composer.Text() != "line one\nline two" {
		t.Fatalf("failed send wiped composer prompt! got %q", a.composer.Text())
	}
	if a.composer.Target() != "" {
		t.Fatalf("expected stale target cleared after failed send, got %q", a.composer.Target())
	}

	// 5. Draft auto-persists in SQLite and restores into a fresh App instance!
	a2 := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	if got := a2.composer.Text(); got != "line one\nline two" {
		t.Fatalf("expected persisted draft restored on restart, got %q", got)
	}
}

func TestPomodoroToggleWorksWhenFocusedOnOtherNoun(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_, _ = st.Create(ctx, "task", "task-focus-1", map[string]any{"title": "Some task", "status": "todo"})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Press `g p` while focused on a task -> must toggle pomo-default (never error with task ID!)
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if a.ui.statusIsErr {
		t.Fatalf("g p failed while focused on task: %q", a.ui.statusMsg)
	}
	pomo, err := st.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-default"})
	if err != nil || pomo.StringProp("state") != "focus" {
		t.Fatalf("expected pomo-default state=focus, got err=%v state=%q", err, pomo.StringProp("state"))
	}
}

func TestUniversalTypedRecordFormAllWidgets(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// 1. Open typed form on `setting:mux.layout` (enum with default radio mode) -> auto-focuses `value`
	layoutRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "mux.layout"})
	a.openRecordForm(layoutRec)
	fp, ok := formPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected overlayForm open")
	}
	if got := fp.Fields()[fp.FieldIndex()].Name; got != "value" {
		t.Fatalf("expected setting form to focus value field, got %q", got)
	}
	// Press `l` in radio mode -> cycles grid -> columns, then `:w!` saves in place!
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	for _, k := range []keymap.Key{{Name: ":", Rune: ':'}, {Name: "w", Rune: 'w'}, {Name: "!", Rune: '!'}, {Name: "enter"}} {
		a.HandleKeyForTest(k)
	}
	updatedLayout, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "mux.layout"})
	if updatedLayout.StringProp("value") != "columns" {
		t.Fatalf("expected radio l to cycle grid -> columns, got %q", updatedLayout.StringProp("value"))
	}

	// 2. Switch ui.enum_widget to "dropdown" and open fuzzy autocomplete dropdown on mux.layout!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.enum_widget"}, "value", "dropdown")
	a.refreshCacheIfNeeded()
	a.openRecordForm(updatedLayout)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if dd, ok := dropdownPage(a); !ok || dd.MultiSelect() {
		t.Fatalf("expected single-select fuzzy dropdown open")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "foc" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	for _, k := range []keymap.Key{{Name: ":", Rune: ':'}, {Name: "w", Rune: 'w'}, {Name: "!", Rune: '!'}, {Name: "enter"}} {
		a.HandleKeyForTest(k)
	}
	updatedLayout, _ = st.Get(ctx, domain.Ref{Kind: "setting", ID: "mux.layout"})
	if updatedLayout.StringProp("value") != "focus" {
		t.Fatalf("expected dropdown autocomplete to select focus, got %q", updatedLayout.StringProp("value"))
	}

	// 3. Open typed form on `setting:ui.inspector` (bool) -> space toggles false!
	inspRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.inspector"})
	a.openRecordForm(inspRec)
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	for _, k := range []keymap.Key{{Name: ":", Rune: ':'}, {Name: "w", Rune: 'w'}, {Name: "!", Rune: '!'}, {Name: "enter"}} {
		a.HandleKeyForTest(k)
	}
	updatedInsp, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.inspector"})
	if updatedInsp.BoolProp("value") {
		t.Fatalf("expected bool toggle to flip ui.inspector to false")
	}

	// 4. Open typed form on `setting:agent.default_harness` (ref -> harness) -> fuzzy picker shows human titles!
	hRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"})
	a.openRecordForm(hRec)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if _, ok := dropdownPage(a); !ok {
		t.Fatalf("expected ref picker dropdown open for harness")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "codex" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	for _, k := range []keymap.Key{{Name: ":", Rune: ':'}, {Name: "w", Rune: 'w'}, {Name: "!", Rune: '!'}, {Name: "enter"}} {
		a.HandleKeyForTest(k)
	}
	updatedH, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"})
	if updatedH.StringProp("value") != "codex" {
		t.Fatalf("expected ref picker to set default_harness=codex, got %q", updatedH.StringProp("value"))
	}

	// 5. Multiselect mode (`ui.enum_widget = multiselect`) toggles multiple enum checkboxes!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.enum_widget"}, "value", "multiselect")
	a.refreshCacheIfNeeded()
	a.openRecordForm(layoutRec)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if dd, ok := dropdownPage(a); !ok || !dd.MultiSelect() {
		t.Fatalf("expected multiselect checklist open")
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"}) // toggle first option (grid)
	a.HandleKeyForTest(keymap.Key{Name: "down"})
	a.HandleKeyForTest(keymap.Key{Name: "tab"}) // toggle second option (columns)
	pickFocused(a)
	a.RenderFrame(&sink)
	if _, ok := dropdownPage(a); ok {
		t.Fatalf("expected multiselect dropdown closed after confirm")
	}
}

func TestAllPagesScrollWithCursor(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	for i := 1; i <= 60; i++ {
		_, _ = st.Create(ctx, "task", fmt.Sprintf("task-s-%02d", i), map[string]any{
			"title":  fmt.Sprintf("Scrollable Task #%02d", i),
			"status": "todo",
			"level":  1,
			"order":  i * 10,
		})
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(120, 24) // small viewport height so 60 tasks overflow heavily!

	// 1. Tasks page: jump to last task (#60) with `G` -> viewport MUST scroll so Task #60 renders!
	a.ui.page = pageTasks
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	sink.Reset()
	a.RenderFrame(&sink)
	if a.tasksFacts().Extra["scroll"] == "0" {
		t.Fatalf("expected tasks_page scroll > 0 after G on 60 tasks, got %s", a.tasksFacts().Extra["scroll"])
	}
	if !strings.Contains(sink.String(), "Scrollable Task #60") {
		t.Fatalf("expected Scrollable Task #60 rendered on screen after G")
	}
	// Jump back to top with `g g` -> scroll resets to 0 and Task #01 renders!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	sink.Reset()
	a.RenderFrame(&sink)
	if a.tasksFacts().Extra["scroll"] != "0" || !strings.Contains(sink.String(), "Scrollable Task #01") {
		t.Fatalf("expected gg to return scroll to 0 and show Task #01, scroll=%s", a.tasksFacts().Extra["scroll"])
	}

	// 2. Tasks Modal (`T`): jump to bottom with `G` -> modal scrolls to Task #60!
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	sink.Reset()
	a.RenderFrame(&sink)
	if mf, _ := a.modalFacts(overlayTasks); mf.Extra["scroll"] == "0" {
		t.Fatalf("expected tasks_modal scroll > 0 after G, got %s", mf.Extra["scroll"])
	}
	if !strings.Contains(sink.String(), "Scrollable Task #60") {
		t.Fatalf("expected Scrollable Task #60 rendered inside Tasks modal after G")
	}
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})

	// 3. Data Explorer: jump to bottom row of tasks -> table scrolls!
	a.openHostedPage(pageData, data.Table())
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	sink.Reset()
	a.RenderFrame(&sink)
	if n := a.motionTarget(a.baseFacts()).size; n < 20 || !strings.Contains(screenText(a), fmt.Sprintf("-%[1]d/%[1]d", n)) {
		t.Fatalf("expected the Data table to scroll to its last of %d rows after G:\n%s", n, screenText(a))
	}

	// 4. Config page (Bindings tab has 50+ rows): jump to bottom with `G` -> Config scrolls!
	a.openHostedPage(pageConfig, config.Tab(1)) // Bindings tab
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	sink.Reset()
	a.RenderFrame(&sink)
	if n := a.motionTarget(a.baseFacts()).size; n < 20 || !strings.Contains(screenText(a), fmt.Sprintf("-%[1]d/%[1]d", n)) {
		t.Fatalf("expected Config bindings tab to scroll to its last of %d rows after G:\n%s", n, screenText(a))
	}
}

func TestUniversalTagPickerAndFilter(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	t1, _ := st.Create(ctx, "task", "task-tag-1", map[string]any{"title": "Alpha task", "status": "todo", "level": 1, "order": 10})
	_, _ = st.Create(ctx, "task", "task-tag-2", map[string]any{"title": "Beta task", "status": "todo", "level": 1, "order": 20})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	a.ui.page = pageTasks
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Press `#` on Alpha task -> opens multi-select tag picker!
	a.HandleKeyForTest(keymap.Key{Name: "#", Rune: '#'})
	if dd, ok := dropdownPage(a); a.ui.overlay != overlayForm || !ok || !dd.MultiSelect() {
		t.Fatalf("expected # to open multiselect tag picker")
	}
	// Type "queue:tdd", toggle with Tab, confirm with Enter!
	for _, r := range "queue:tdd" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	pickFocused(a)
	reloaded, _ := st.Get(ctx, t1.Ref())
	if !reloaded.HasTag("queue:tdd") {
		t.Fatalf("expected #queue:tdd attached via picker, got tags=%v", reloaded.Tags())
	}

	// Global tag filter (`g #`) -> filter to queue:tdd -> only Alpha task remains in cache.tasks!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "#", Rune: '#'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g # to open global tag filter picker")
	}
	for _, r := range "queue:tdd" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.activeTagFilter != "queue:tdd" || len(a.ui.cache.tasks) != 1 || a.ui.cache.tasks[0].ID != t1.ID {
		t.Fatalf("expected activeTagFilter=queue:tdd showing only Alpha, filter=%q count=%d", a.ui.activeTagFilter, len(a.ui.cache.tasks))
	}
}

func TestAllActionBindingsSeededUnfilteredInDataAndRebindable(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)

	// Activate both a global tag filter and a main-page search query to prove Data NEVER silently filters!
	a.ui.activeTagFilter = "queue:tdd"
	a.ui.searchBuf.Set("nonexistent-xyz")
	a.ui.page = pageData
	a.refreshCacheIfNeeded()

	// Select `binding` in Data Explorer
	schemas := newPageSnapshot(a).Schemas()
	bindIdx := slices.IndexFunc(schemas, func(sc domain.NounSchema) bool { return sc.Kind == "binding" })
	if bindIdx < 0 {
		t.Fatalf("expected binding kind in Data Explorer, got %v", schemas)
	}
	a.tellShown(data.Noun(bindIdx))
	a.refreshCacheIfNeeded()
	total := newPageSnapshot(a).Count("binding")
	// shown lists the table's rows as the cursor visits them.
	shown := func() []string {
		var ids []string
		for i := range a.motionTarget(a.baseFacts()).size {
			a.tellShown(page.Select{Index: i})
			rec, _ := a.focusedRecord()
			ids = append(ids, rec.ID)
		}
		return ids
	}

	wantPaneBindings := []string{
		"spec.pane.spawn",
		"spec.pane.send",
		"spec.pane.attach",
		"spec.pane.stop",
		"spec.pane.assign_task",
		"spec.pane.cycle_layout",
		"spec.pane.zoom",
		"spec.pane.switch_workspace",
	}
	rows := shown()
	for _, id := range wantPaneBindings {
		if !slices.Contains(rows, id) {
			t.Fatalf("expected Data -> binding to contain %q even with activeTagFilter+mainSearch set (total=%d)", id, len(rows))
		}
	}
	if len(rows) != total {
		t.Fatalf("expected Data -> binding to show ALL %d bindings unfiltered, got %d", total, len(rows))
	}

	// Explicit `/` inside Data narrows to pane bindings, and `esc` restores all bindings!
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	for _, r := range "pane" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.refreshCacheIfNeeded()
	if n := len(shown()); n < len(wantPaneBindings) || n >= total {
		t.Fatalf("expected explicit Data /pane filter to narrow rows, got %d of %d", n, total)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.refreshCacheIfNeeded()
	if n := len(shown()); n != total {
		t.Fatalf("expected esc to clear Data filter and restore all %d bindings, got %d", total, n)
	}

	// Rebind `spec.pane.zoom` from `z` -> `Z` and verify keymap.Resolver immediately switches!
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.pane.zoom"}, "key", "Z"); err != nil {
		t.Fatalf("rebind spec.pane.zoom: %v", err)
	}
	a.refreshCacheIfNeeded()
	paneFacts := domain.Facts{Page: "agents", MajorMode: "normal", MinorModes: []string{"minor.pane"}, FocusedKind: "pane", HasFocus: true}
	if res := a.keymap.Feed("z", paneFacts); res.Matched && res.Binding.Action == "pane.zoom" {
		t.Fatalf("expected old key `z` to stop firing pane.zoom after rebind, got %+v", res)
	}
	if res := a.keymap.Feed("Z", paneFacts); !res.Matched || res.Binding.Action != "pane.zoom" {
		t.Fatalf("expected new key `Z` to fire pane.zoom after rebind, got %+v", res)
	}

	// Config -> Bindings tab renders binding details cleanly (never blank) and supports `/` filter!
	a.openHostedPage(pageConfig, config.Tab(1))
	a.refreshCacheIfNeeded()
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "[ON]") || !strings.Contains(sink.String(), "insert") {
		t.Fatalf("expected Config -> Bindings tab to display binding status/mode details")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	for _, r := range "pane.zoom" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	sink.Reset()
	a.RenderFrame(&sink)
	txt := screenText(a)
	if !strings.Contains(txt, "minor.pane") || !strings.Contains(txt, "pane.zoom") {
		t.Fatalf("expected Config -> Bindings `/pane.zoom` filter to show minor.pane + pane.zoom bindings")
	}
}

func TestFocusStyleDynamicRecordShowAndDeepGraph(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	parent, _ := st.Create(ctx, "task", "task-root", map[string]any{"title": "Deep Graph Root", "status": "in_progress", "level": 1})
	child, _ := st.Create(ctx, "task", "task-child", map[string]any{"title": "Child Subtask", "status": "todo", "level": 2, "parentId": parent.ID})
	doc, _ := st.Create(ctx, "document", "doc-spec", map[string]any{"title": "Architecture Spec", "taskId": parent.ID, "status": "draft"})
	pr, _ := st.Create(ctx, "pr", "pr-42", map[string]any{"title": "PR #42 Graph Engine", "taskId": parent.ID, "status": "open"})
	_, _ = st.Create(ctx, "turn", "turn-1", map[string]any{"prompt": "Wire dynamic Show page", "taskId": parent.ID, "status": "done"})
	_, _ = st.Relate(ctx, parent.Ref(), "tagged", domain.Ref{Kind: "tag", ID: "tag-urgent"}, nil)

	// 1. Auto-synced bidirectional graph works immediately for both 1-hop and 2-hop!
	gRoot, err := st.ConnectedGraph(ctx, parent.Ref(), 2)
	if err != nil {
		t.Fatalf("ConnectedGraph root: %v", err)
	}
	if len(gRoot.Direct) < 5 {
		t.Fatalf("expected >=5 direct connections on root task (child, doc, pr, turn, tag), got %d", len(gRoot.Direct))
	}
	gDoc, err := st.ConnectedGraph(ctx, doc.Ref(), 2)
	if err != nil {
		t.Fatalf("ConnectedGraph doc: %v", err)
	}
	found2HopPR := false
	for _, n := range gDoc.Indirect {
		if n.Record.Ref() == pr.Ref() && n.ViaRef == parent.Ref() {
			found2HopPR = true
		}
	}
	if !found2HopPR {
		t.Fatalf("expected 2-hop indirect graph from doc to discover sibling PR via parent task, got %+v", gDoc.Indirect)
	}

	// 2. Focus-style Show page opens via `g o` with dynamic sections and infinite drill-down + backspace trail!
	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 44)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// Press `g o` on the focused root task -> opens Focus-style Show page!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if a.ui.page != pageShow || a.showRef() != parent.Ref() {
		t.Fatalf("expected g o to open Show page for %s, got page=%s ref=%s", parent.Ref(), a.ui.page, a.showRef())
	}
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	frame := sink.String()
	for _, want := range []string{"Deep Graph Root", "PROPERTIES", "DOCUMENTS & ARTIFACTS (1)", "PULL REQUESTS (1)", "TASKS (1)", "Architecture Spec"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("expected Show page frame to contain %q", want)
		}
	}
	// Sections with zero connected records (e.g. VIDEOS, SLACK MESSAGES) must NOT appear!
	if strings.Contains(frame, "VIDEOS (") || strings.Contains(frame, "SLACK MESSAGES (") {
		t.Fatalf("expected dynamic Show page to omit unconnected sections")
	}

	// Drill into doc-spec via Show items and verify 2-hop section appears + backspace pops back!
	a.tell(pageShow, page.Show{Record: doc})
	if rec, _ := a.focusedRecord(); rec.Ref() != doc.Ref() {
		t.Fatalf("expected doc-spec row in parent task Show page items")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if f, _ := a.factsOf(pageShow); a.showRef() != doc.Ref() || f.Extra["stack"] != "1" || f.Extra["stackTop"] != parent.Ref().String() {
		t.Fatalf("expected enter to drill into doc-spec and push parent onto stack, got ref=%s stack=%s top=%s", a.showRef(), f.Extra["stack"], f.Extra["stackTop"])
	}
	sink.Reset()
	a.RenderFrame(&sink)
	if !strings.Contains(sink.String(), "CONNECTED VIA NEIGHBORS") || !strings.Contains(sink.String(), child.Title()) {
		t.Fatalf("expected doc Show page to surface 2-hop connected neighbors via parent task")
	}

	// Opt-out setting `ui.show_2hop=false` hides 2-hop section cleanly!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.show_2hop"}, "value", false)
	a.refreshCacheIfNeeded()
	sink.Reset()
	a.RenderFrame(&sink)
	if strings.Contains(sink.String(), "CONNECTED VIA NEIGHBORS") {
		t.Fatalf("expected ui.show_2hop=false to hide 2-hop section")
	}

	// Backspace pops back to parent task, second backspace returns to Tasks page!
	a.HandleKeyForTest(keymap.Key{Name: "backspace"})
	if a.ui.page != pageShow || a.showRef() != parent.Ref() {
		t.Fatalf("expected first backspace to pop back to parent task, got page=%s ref=%s", a.ui.page, a.showRef())
	}
	a.HandleKeyForTest(keymap.Key{Name: "backspace"})
	if a.ui.page != pageTasks {
		t.Fatalf("expected second backspace to return to originating Tasks page, got %s", a.ui.page)
	}

	// Verify CLI/MCP `record.graph` parity!
	res, err := disp.Execute(ctx, "record.graph", map[string]any{"kind": "document", "id": doc.ID, "depth": 2})
	if err != nil {
		t.Fatalf("record.graph failed: %v", err)
	}
	if !strings.Contains(res.Message, "direct") {
		t.Fatalf("unexpected record.graph message: %q", res.Message)
	}
}

func TestPickersForAllCyclingActions(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	tk, _ := st.Create(ctx, "task", "task-pick-1", map[string]any{"title": "Picker Target Task", "status": "todo", "priority": "p2", "level": 1})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// 1. `S` -> task.pick_status -> pick "blocked" directly!
	a.HandleKeyForTest(keymap.Key{Name: "S", Rune: 'S'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected S to open task status picker")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "blocked" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("status") != "blocked" {
		t.Fatalf("expected status=blocked via picker, got %q", got.StringProp("status"))
	}

	// 2. `P` -> task.pick_priority -> pick "p0" directly!
	a.HandleKeyForTest(keymap.Key{Name: "P", Rune: 'P'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected P to open task priority picker")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "p0" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	got, _ = st.Get(ctx, tk.Ref())
	if got.StringProp("priority") != "p0" {
		t.Fatalf("expected priority=p0 via picker, got %q", got.StringProp("priority"))
	}

	// 3. `g l` -> pane.pick_layout -> pick "columns"!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g l to open layout picker")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "columns" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.muxLayout != "columns" {
		t.Fatalf("expected muxLayout=columns via picker, got %q", a.ui.muxLayout)
	}

	// 4. `g T` -> ui.theme.pick -> pick "emerald"!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g T to open theme picker")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "emerald" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	thSetting, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"})
	if thSetting.StringProp("value") != "emerald" {
		t.Fatalf("expected ui.theme=emerald via picker, got %q", thSetting.StringProp("value"))
	}

	// 5. `g j` -> ui.page.pick -> jump directly to "Config · Bindings"!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g j to open page/tab/noun jump picker")
	}
	for _, r := range "Bindings" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if rec, ok := a.focusedRecord(); a.ui.page != pageConfig || !ok || rec.Kind != "binding" {
		t.Fatalf("expected g j 'Bindings' to jump to the Bindings tab of Config, got page=%s focused=%s", a.ui.page, rec.Ref())
	}

	// 6. `g P` -> pomodoro.pick -> pick "break" directly!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "P", Rune: 'P'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g P to open pomodoro picker")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'}) // a short list starts in normal mode
	for _, r := range "Break" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	pomo, _ := st.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-default"})
	if pomo.StringProp("state") != "break" {
		t.Fatalf("expected pomodoro state=break via picker, got %q", pomo.StringProp("state"))
	}

	// 7. `g k` -> pipeline.pick -> jump to Pipelines page!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "k", Rune: 'k'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected g k to open pipeline picker")
	}
	pickFocused(a)
	if a.ui.page != pagePipelines {
		t.Fatalf("expected g k to jump to Pipelines page, got %s", a.ui.page)
	}
}

func TestTaskIndentOutdentInPlaceNormalAndInsertMode(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	p1, _ := st.Create(ctx, "task", "t-p1", map[string]any{"title": "P1", "level": 1, "order": 10})
	tA, _ := st.Create(ctx, "task", "t-a", map[string]any{"title": "A", "parentId": p1.ID, "level": 2, "order": 10})
	tX, _ := st.Create(ctx, "task", "t-x", map[string]any{"title": "X", "parentId": p1.ID, "level": 2, "order": 20})
	tB, _ := st.Create(ctx, "task", "t-b", map[string]any{"title": "B", "parentId": p1.ID, "level": 2, "order": 30})
	p2, _ := st.Create(ctx, "task", "t-p2", map[string]any{"title": "P2", "level": 1, "order": 20})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	wantOrder := []string{p1.ID, tA.ID, tX.ID, tB.ID, p2.ID}
	checkOrder := func(step string) {
		t.Helper()
		a.refreshCacheIfNeeded()
		got := make([]string, len(a.ui.cache.tasks))
		for i, tk := range a.ui.cache.tasks {
			got[i] = tk.ID
		}
		if strings.Join(got, ",") != strings.Join(wantOrder, ",") {
			t.Fatalf("%s: visual order jumped! got=%v want=%v", step, got, wantOrder)
		}
	}
	checkOrder("initial")

	// Focus X (row 2) -> Tab in NORMAL mode indents X under A, exact same row 2, level 3!
	a.tell(pageTasks, tasks.SelectTask(2))
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	checkOrder("after normal Tab indent")
	gotX, _ := st.Get(ctx, tX.Ref())
	if gotX.StringProp("parentId") != tA.ID || gotX.IntProp("level") != 3 || a.taskCursorIdx() != 2 {
		t.Fatalf("expected X indented under A at level 3 row 2, got parent=%q level=%d idx=%d", gotX.StringProp("parentId"), gotX.IntProp("level"), a.taskCursorIdx())
	}

	// Enter INSERT mode on X -> Shift+Tab (backtab) outdents X in place while STAYING in INSERT mode!
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if !a.tasksEditing() || a.ui.majorMode != "insert" {
		t.Fatalf("expected INSERT mode on X")
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	checkOrder("after insert Shift+Tab outdent #1")
	if !a.tasksEditing() || a.ui.majorMode != "insert" {
		t.Fatalf("expected Shift+Tab in insert mode to stay in insert mode")
	}
	gotX, _ = st.Get(ctx, tX.Ref())
	if gotX.StringProp("parentId") != p1.ID || gotX.IntProp("level") != 2 || a.taskCursorIdx() != 2 {
		t.Fatalf("expected X back under P1 at level 2 row 2, got parent=%q level=%d idx=%d", gotX.StringProp("parentId"), gotX.IntProp("level"), a.taskCursorIdx())
	}

	// Shift+Tab AGAIN in INSERT mode -> X becomes root right after P1 (level 1), adopts B (level 2), ZERO row jump!
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	checkOrder("after insert Shift+Tab outdent #2")
	gotX, _ = st.Get(ctx, tX.Ref())
	gotB, _ := st.Get(ctx, tB.Ref())
	if gotX.StringProp("parentId") != "" || gotX.IntProp("level") != 1 {
		t.Fatalf("expected X root level 1, got parent=%q level=%d", gotX.StringProp("parentId"), gotX.IntProp("level"))
	}
	if gotB.StringProp("parentId") != tX.ID || gotB.IntProp("level") != 2 {
		t.Fatalf("expected trailing sibling B adopted under X at same level 2, got parent=%q level=%d", gotB.StringProp("parentId"), gotB.IntProp("level"))
	}

	// Tab in INSERT mode re-indents X back under P1 without jumping!
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	checkOrder("after insert Tab re-indent")
	gotX, _ = st.Get(ctx, tX.Ref())
	if gotX.StringProp("parentId") != p1.ID || gotX.IntProp("level") != 2 {
		t.Fatalf("expected X re-indented under P1 level 2, got parent=%q level=%d", gotX.StringProp("parentId"), gotX.IntProp("level"))
	}
}

func TestManyToManyPipelineStepsAttachReorderDetach(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)

	// 1. Create a standalone reusable step (NO single pipelineId FK!)
	res, err := disp.Execute(ctx, "step.create", map[string]any{
		"name":     "Security Audit",
		"stepKind": "shell",
		"command":  "go vet ./...",
	})
	if err != nil {
		t.Fatalf("step.create standalone: %v", err)
	}
	stepRec := res.Data.(domain.Record)
	if stepRec.StringProp("pipelineId") != "" {
		t.Fatalf("expected standalone step with empty pipelineId, got %q", stepRec.StringProp("pipelineId"))
	}

	// 2. Attach the same step to BOTH pipe-tdd-7step and pipe-delegate!
	if _, err := disp.Execute(ctx, "pipeline.attach_step", map[string]any{"pipelineId": "pipe-tdd-7step", "stepId": stepRec.ID}); err != nil {
		t.Fatalf("attach to tdd: %v", err)
	}
	if _, err := disp.Execute(ctx, "pipeline.attach_step", map[string]any{"pipelineId": "pipe-delegate", "stepId": stepRec.ID}); err != nil {
		t.Fatalf("attach to delegate: %v", err)
	}

	// 3. Reorder step up in pipe-delegate -> must ONLY affect pipe-delegate, not pipe-tdd-7step!
	if _, err := disp.Execute(ctx, "step.move", map[string]any{"id": stepRec.ID, "direction": "up", "pipelineId": "pipe-delegate"}); err != nil {
		t.Fatalf("step.move in delegate: %v", err)
	}
	delPipe, _ := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-delegate"})
	tddPipe, _ := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"})
	delSteps, _ := pipeline.LoadStepRecords(ctx, st, delPipe)
	tddSteps, _ := pipeline.LoadStepRecords(ctx, st, tddPipe)
	if len(delSteps) != 3 || delSteps[1].ID != stepRec.ID {
		t.Fatalf("expected Security Audit at index 1 of pipe-delegate (len 3), got len=%d ids=%v", len(delSteps), delSteps)
	}
	if len(tddSteps) != 8 || tddSteps[7].ID != stepRec.ID {
		t.Fatalf("expected Security Audit untouched at end (index 7) of pipe-tdd-7step, got len=%d", len(tddSteps))
	}

	// 4. Detach from pipe-delegate -> removed from pipe-delegate, STILL in pipe-tdd-7step & step preserved!
	if _, err := disp.Execute(ctx, "pipeline.detach_step", map[string]any{"pipelineId": "pipe-delegate", "stepId": stepRec.ID}); err != nil {
		t.Fatalf("detach from delegate: %v", err)
	}
	delSteps, _ = pipeline.LoadStepRecords(ctx, st, delPipe)
	tddSteps, _ = pipeline.LoadStepRecords(ctx, st, tddPipe)
	if len(delSteps) != 2 {
		t.Fatalf("expected 2 steps in pipe-delegate after detach, got %d", len(delSteps))
	}
	if len(tddSteps) != 8 {
		t.Fatalf("expected 8 steps still in pipe-tdd-7step after detach from delegate, got %d", len(tddSteps))
	}
	if _, err := st.Get(ctx, stepRec.Ref()); err != nil {
		t.Fatalf("expected shared step record preserved after detach: %v", err)
	}
}
