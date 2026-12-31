package app

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func renderApp(a *App) {
	var sink bytes.Buffer
	a.RenderFrame(&sink)
}

func pressKeys(a *App, names ...string) {
	for _, n := range names {
		k := keymap.Key{Name: n}
		if len(n) == 1 {
			k.Rune = rune(n[0])
		}
		a.HandleKeyForTest(k)
	}
}

func TestLaneMotionsViewportHMLOnMultiPageTasks(t *testing.T) {
	titles := make([]string, 50)
	for i := range titles {
		titles[i] = fmt.Sprintf("Task %02d", i+1)
	}
	a := newTasksModalTestApp(t, 120, 18, titles...)
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	renderApp(a)

	// Jump to the bottom (page 5 of 5) and render so the viewport settles at the last page.
	pressKeys(a, "G")
	renderApp(a)

	f, ok := a.hostedFacts()
	if !ok || !f.Cursor.HasViewport {
		t.Fatalf("expected Tasks cursor with HasViewport=true, got %+v", f.Cursor)
	}
	if f.Cursor.ViewTop == 0 {
		t.Fatalf("expected scrolled viewport past row 0 on 50-task list, got ViewTop=0 ViewBottom=%d", f.Cursor.ViewBottom)
	}
	wantTop := f.Cursor.ViewTop
	wantBot := f.Cursor.ViewBottom
	wantMid := wantTop + (wantBot-wantTop+1)/2

	// H must jump to top of the visible viewport (page 5), NOT row 0.
	pressKeys(a, "H")
	fAfterH, _ := a.hostedFacts()
	if fAfterH.Cursor.At != wantTop {
		t.Fatalf("H landed on %d, want viewport top %d (must not jump to 0)", fAfterH.Cursor.At, wantTop)
	}

	// M must jump to middle of the visible viewport.
	pressKeys(a, "M")
	fAfterM, _ := a.hostedFacts()
	if fAfterM.Cursor.At != wantMid {
		t.Fatalf("M landed on %d, want viewport mid %d", fAfterM.Cursor.At, wantMid)
	}

	// L must jump to bottom of the visible viewport.
	pressKeys(a, "L")
	fAfterL, _ := a.hostedFacts()
	if fAfterL.Cursor.At != wantBot {
		t.Fatalf("L landed on %d, want viewport bottom %d", fAfterL.Cursor.At, wantBot)
	}
}

func TestLaneMotionsCurlyBraceRootJumpTasksAndDataTree(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 28)
	r1, _ := a.store.Create(ctx, "task", "root-1", map[string]any{"title": "Root 1", "level": 1, "order": 10})
	_, _ = a.store.Create(ctx, "task", "child-1a", map[string]any{"title": "Child 1a", "parentId": r1.ID, "level": 2, "order": 10})
	_, _ = a.store.Create(ctx, "task", "child-1b", map[string]any{"title": "Child 1b", "parentId": r1.ID, "level": 2, "order": 20})
	r2, _ := a.store.Create(ctx, "task", "root-2", map[string]any{"title": "Root 2", "level": 1, "order": 20})
	_, _ = a.store.Create(ctx, "task", "child-2a", map[string]any{"title": "Child 2a", "parentId": r2.ID, "level": 2, "order": 10})
	_, _ = a.store.Create(ctx, "task", "root-3", map[string]any{"title": "Root 3", "level": 1, "order": 30})
	a.refreshCacheIfNeeded()

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	renderApp(a)

	focusedID := func() string {
		rec, ok := a.focusedRecord()
		if !ok {
			return ""
		}
		return rec.ID
	}

	if got := focusedID(); got != "root-1" {
		t.Fatalf("start focused = %q, want root-1", got)
	}
	// Step into nested child-1b, then } jumps straight to root-2.
	pressKeys(a, "j", "j")
	if got := focusedID(); got != "child-1b" {
		t.Fatalf("nested focused = %q, want child-1b", got)
	}
	pressKeys(a, "}")
	if got := focusedID(); got != "root-2" {
		t.Fatalf("} from child-1b focused = %q, want root-2", got)
	}
	pressKeys(a, "}")
	if got := focusedID(); got != "root-3" {
		t.Fatalf("second } focused = %q, want root-3", got)
	}
	// Clamps at last root.
	pressKeys(a, "}")
	if got := focusedID(); got != "root-3" {
		t.Fatalf("clamped } focused = %q, want root-3", got)
	}
	// 2{ jumps back two roots to root-1.
	pressKeys(a, "2", "{")
	if got := focusedID(); got != "root-1" {
		t.Fatalf("2{ focused = %q, want root-1", got)
	}

	// Verify Data page Tree view (`f` to switch to tree) also supports { / }.
	a.openHostedPage(pageData, data.Table())
	for i, sc := range newPageSnapshot(a).Schemas() {
		if sc.Kind == "task" {
			a.tellShown(data.Noun(i))
			break
		}
	}
	renderApp(a)
	pressKeys(a, "f") // switch from Table to Tree (preserves focused record: root-3)
	renderApp(a)
	pressKeys(a, "g", "g") // jump to top of tree -> root-1
	if got := focusedID(); got != "root-1" {
		t.Fatalf("data tree top = %q, want root-1", got)
	}
	pressKeys(a, "}")
	if got := focusedID(); got != "root-2" {
		t.Fatalf("data tree } = %q, want root-2", got)
	}
	pressKeys(a, "{")
	if got := focusedID(); got != "root-1" {
		t.Fatalf("data tree { = %q, want root-1", got)
	}
}

func TestLaneMotionsReadlineNormalModeAndPickerWrapAround(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 24, "Alpha", "Beta", "Gamma")
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	renderApp(a)

	// In normal mode at index 0, ctrl+p wraps to bottom (2); ctrl+n wraps back to 0.
	pressKeys(a, "ctrl+p")
	if f, _ := a.hostedFacts(); f.Cursor.At != 2 {
		t.Fatalf("normal ctrl+p at 0 = %d, want 2 (wrapped)", f.Cursor.At)
	}
	pressKeys(a, "ctrl+n")
	if f, _ := a.hostedFacts(); f.Cursor.At != 0 {
		t.Fatalf("normal ctrl+n at bottom = %d, want 0 (wrapped)", f.Cursor.At)
	}

	// Open command palette (:): immediately pressing ctrl+p in insert mode jumps to bottom!
	pressKeys(a, ":")
	renderApp(a)
	n := len(a.overlayActionsList(a.currentFacts()))
	if n < 3 {
		t.Fatalf("expected palette items, got %d", n)
	}
	pressKeys(a, "ctrl+p")
	if got := pickerCursor(a); got != n-1 {
		t.Fatalf("palette ctrl+p on open = %d, want %d", got, n-1)
	}
	pressKeys(a, "ctrl+n")
	if got := pickerCursor(a); got != 0 {
		t.Fatalf("palette ctrl+n from bottom = %d, want 0", got)
	}

	// Switch to picker normal mode (esc): ctrl+p wraps to bottom too!
	pressKeys(a, "esc", "ctrl+p")
	if got := pickerCursor(a); got != n-1 {
		t.Fatalf("palette picker-mode ctrl+p = %d, want %d", got, n-1)
	}
	pressKeys(a, "esc")

	// Opt-out setting ui.readline_wrap=false disables wrapping while keeping ctrl+n/ctrl+p active.
	_, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.readline_wrap"}, "value", false)
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.tell(pageTasks, tasks.SelectTask(0))
	pressKeys(a, "ctrl+p")
	if f, _ := a.hostedFacts(); f.Cursor.At != 0 {
		t.Fatalf("ctrl+p with ui.readline_wrap=false = %d, want 0 (clamped)", f.Cursor.At)
	}
	pressKeys(a, "ctrl+n")
	if f, _ := a.hostedFacts(); f.Cursor.At != 1 {
		t.Fatalf("ctrl+n with ui.readline_wrap=false = %d, want 1", f.Cursor.At)
	}
}

func TestTasksInsertModeEnterCreatesNewTask(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 24, "First task")
	useTasksLayout(t, a, "split") // enter edits in the split layout only
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	renderApp(a)

	// Normal mode enter enters insert mode, typing + enter commits and creates task #2 in insert mode.
	pressKeys(a, "enter", "!", "enter")
	if got := len(a.ui.cache.tasks); got != 2 {
		t.Fatalf("expected 2 tasks after edited enter in insert mode, got %d", got)
	}
	if a.ui.majorMode != "insert" {
		t.Fatalf("expected insert mode on new task, got %q", a.ui.majorMode)
	}

	// Pressing enter again on an unmodified blank task creates task #3 in insert mode.
	pressKeys(a, "enter")
	if got := len(a.ui.cache.tasks); got != 3 {
		t.Fatalf("expected 3 tasks after unmodified enter in insert mode, got %d", got)
	}
	if a.ui.majorMode != "insert" {
		t.Fatalf("expected insert mode on third task, got %q", a.ui.majorMode)
	}
	pressKeys(a, "esc")
	if a.ui.majorMode != "normal" {
		t.Fatalf("expected normal mode after esc, got %q", a.ui.majorMode)
	}
}

func TestUniversalReadlineNewlineInTasksAndAllTextFields(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 24, "Line 1")
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	renderApp(a)

	// In Tasks outliner insert mode: shift+enter and alt+enter insert newlines via ui.readline,
	// while plain enter still commits and creates a new task untouched!
	pressKeys(a, "A", "shift+enter", "a", "alt+enter", "b", "esc")
	got, err := a.store.Get(ctx, a.ui.cache.tasks[0].Ref())
	if err != nil {
		t.Fatal(err)
	}
	if want := "Line 1\na\nb"; got.TaskBody() != want {
		t.Fatalf("tasks inline edit body = %q, want %q", got.TaskBody(), want)
	}

	// Single-line palette filter ignores newline without corrupting the query.
	pressKeys(a, ":", "a", "shift+enter", "alt+enter", "b")
	if f, ok := a.dialogFacts(); !ok || f.EditText != "ab" {
		t.Fatalf("palette single-line buffer = %q, want %q (ok=%v)", f.EditText, "ab", ok)
	}
	pressKeys(a, "esc", "esc")

	// Disabling bind.rl.newline_alt in config disables alt+enter everywhere with zero Go changes.
	if _, err := a.store.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "bind.rl.newline_alt"}, "enabled", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	pressKeys(a, "A", "alt+enter", "c", "esc")
	got2, err := a.store.Get(ctx, a.ui.cache.tasks[0].Ref())
	if err != nil {
		t.Fatal(err)
	}
	if want := "Line 1\na\nbc"; got2.TaskBody() != want {
		t.Fatalf("disabled alt+enter still inserted newline: body = %q, want %q", got2.TaskBody(), want)
	}
}
