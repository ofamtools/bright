package app

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func TestWrapEditableText(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		cursor    int
		width     int
		wantLines []string
		wantRow   int
		wantCol   int
	}{
		{
			name:      "empty buffer",
			text:      "",
			cursor:    0,
			width:     12,
			wantLines: []string{""},
			wantRow:   0,
			wantCol:   0,
		},
		{
			name:      "short single line",
			text:      "ship modal",
			cursor:    10,
			width:     20,
			wantLines: []string{"ship modal"},
			wantRow:   0,
			wantCol:   10,
		},
		{
			name:      "word wrap preserves trailing space and moves word to line 2",
			text:      "hello world",
			cursor:    11,
			width:     10,
			wantLines: []string{"hello ", "world"},
			wantRow:   1,
			wantCol:   5,
		},
		{
			name:      "cursor at start of wrapped word",
			text:      "hello world",
			cursor:    6,
			width:     10,
			wantLines: []string{"hello ", "world"},
			wantRow:   1,
			wantCol:   0,
		},
		{
			name:      "trailing spaces stay visible for live typing",
			text:      "hello   ",
			cursor:    8,
			width:     10,
			wantLines: []string{"hello   "},
			wantRow:   0,
			wantCol:   8,
		},
		{
			name:      "long unspaced token hard wraps cleanly",
			text:      "abcdefghijklmno",
			cursor:    15,
			width:     10,
			wantLines: []string{"abcdefghij", "klmno"},
			wantRow:   1,
			wantCol:   5,
		},
		{
			name:      "long word after short prefix fills line before hard wrap",
			text:      "hi abcdefghijklm",
			cursor:    16,
			width:     10,
			wantLines: []string{"hi abcdefg", "hijklm"},
			wantRow:   1,
			wantCol:   6,
		},
		{
			name:      "multi-line wrap with cursor on middle line",
			text:      "one two three alpha beta",
			cursor:    8, // 't' in "three"
			width:     10,
			wantLines: []string{"one two ", "three ", "alpha beta"},
			wantRow:   1,
			wantCol:   0,
		},
		{
			name:      "exact-width line wraps trailing space to next line",
			text:      "one two three four five",
			cursor:    19, // 'f' in "five"
			width:     10,
			wantLines: []string{"one two ", "three four", " five"},
			wantRow:   2,
			wantCol:   1,
		},
		{
			name:      "explicit newline breaks line",
			text:      "alpha\nbeta",
			cursor:    10,
			width:     20,
			wantLines: []string{"alpha", "beta"},
			wantRow:   1,
			wantCol:   4,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lines, row, col := render.WrapCells(tc.text, tc.cursor, tc.width)
			if !slices.Equal(lines, tc.wantLines) {
				t.Fatalf("lines = %#v, want %#v", lines, tc.wantLines)
			}
			if row != tc.wantRow || col != tc.wantCol {
				t.Fatalf("cursor = (%d, %d), want (%d, %d)", row, col, tc.wantRow, tc.wantCol)
			}
		})
	}
}

func newTasksModalTestApp(t *testing.T, w, h int, titles ...string) *App {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for i, title := range titles {
		_, err := st.Create(ctx, "task", "", map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": "p1",
			"level":    1,
			"order":    (i + 1) * 10,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(w, h)
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	return a
}

func screenText(a *App) string {
	w, h := a.screen.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := a.screen.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestTasksModalWorksOnNarrowTerminalsAndWrapsFocusedAndInsertText(t *testing.T) {
	longTitle := "Implement full word wrapping for focused tasks and insert mode typing so long sentences never get truncated off screen TAILMARKER"
	otherLong := "Secondary unfocused task with a very long title that should stay compact on one line HIDDENMARKER"
	a := newTasksModalTestApp(t, 80, 24, longTitle, otherLong)

	// Opens cleanly even at 80x24 (<100 cols where old drawer refused to render!)
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.ui.tasksModalOpen() || a.ui.overlay != overlayTasks {
		t.Fatalf("expected Tasks modal open on T at 80x24, got overlay=%q", a.ui.overlay)
	}
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	if a.ui.overlayRect.W == 0 || a.ui.overlayRect.H == 0 {
		t.Fatalf("expected non-empty overlayRect for Tasks modal, got %+v", a.ui.overlayRect)
	}

	scr := screenText(a)
	if !strings.Contains(scr, "TASKS · FOCUSED") {
		t.Fatalf("expected TASKS · FOCUSED header inside modal:\n%s", scr)
	}
	// Focused task must wrap completely so the tail marker is visible (not truncated!).
	if !strings.Contains(scr, "TAILMARKER") {
		t.Fatalf("expected focused task in Tasks modal to wrap so TAILMARKER is visible:\n%s", scr)
	}
	// Unfocused second task stays compact on one line and truncates its tail.
	if strings.Contains(scr, "HIDDENMARKER") {
		t.Fatalf("expected unfocused task to remain single-line truncated, but found HIDDENMARKER:\n%s", scr)
	}

	// Move focus down with j: now the second task wraps and shows HIDDENMARKER, while first truncates.
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.RenderFrame(&sink)
	scr = screenText(a)
	if !strings.Contains(scr, "HIDDENMARKER") {
		t.Fatalf("expected newly focused task to wrap and show HIDDENMARKER:\n%s", scr)
	}

	// Enter insert mode on a new task with `o` and type a long multi-line title.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if !a.tasksEditing() || !a.ui.overlayInsert || a.ui.majorMode != "insert" {
		t.Fatalf("expected insert mode inside Tasks modal, editing=%v overlayInsert=%v major=%s", a.tasksEditing(), a.ui.overlayInsert, a.ui.majorMode)
	}
	typed := "Typing a long live task title inside the tasks modal so every single word wraps visibly onto multiple lines ENDWORD"
	for _, r := range typed {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.RenderFrame(&sink)
	scr = screenText(a)
	if !strings.Contains(scr, "TASKS · INSERT") {
		t.Fatalf("expected TASKS · INSERT badge while editing:\n%s", scr)
	}
	if !strings.Contains(scr, "Typing a long") || !strings.Contains(scr, "ENDWORD") {
		t.Fatalf("expected full typed text wrapped and visible in insert mode:\n%s", scr)
	}

	// Hardware cursor must sit on a wrapped continuation line inside the modal box!
	cx, cy, vis := a.screen.Cursor()
	if !vis {
		t.Fatalf("expected visible hardware cursor while editing task in modal")
	}
	box := a.ui.overlayRect
	if cx <= box.X || cx >= box.X+box.W-1 || cy <= box.Y || cy >= box.Y+box.H-1 {
		t.Fatalf("cursor (%d,%d) outside modal box %+v", cx, cy, box)
	}

	// Move cursor to start of current visual line with ctrl+a -> stays on same wrapped row at left margin!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.RenderFrame(&sink)
	cxStart, cyStart, visStart := a.screen.Cursor()
	if !visStart || cyStart != cy || cxStart >= cx {
		t.Fatalf("expected ctrl+a to move cursor to start of current visual line: start=(%d,%d) end=(%d,%d)", cxStart, cyStart, cx, cy)
	}

	// Pressing T while in insert mode types literal 'T' at visual line start, does NOT close modal!
	beforeT := a.tasksFacts().Extra["editText"]
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	afterT := a.tasksFacts().Extra["editText"]
	if !a.ui.tasksModalOpen() || !a.tasksEditing() || len(afterT) != len(beforeT)+1 || !strings.Contains(afterT, "T") {
		t.Fatalf("T in insert mode should type literal T, got open=%v editing=%v buf=%q", a.ui.tasksModalOpen(), a.tasksEditing(), afterT)
	}

	// First esc exits insert mode into modal normal mode; second esc closes modal.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.tasksModalOpen() || a.tasksEditing() || a.ui.overlayInsert {
		t.Fatalf("first esc should stay in Tasks modal normal mode")
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.tasksModalOpen() || a.ui.overlay != overlayNone {
		t.Fatalf("second esc should close Tasks modal, got %q", a.ui.overlay)
	}
}

func TestTasksPageOutlineWrapsFocusedAndInsertText(t *testing.T) {
	longTitle := "Fix task outline wrapping on the main Tasks page so focused tasks never clip their trailing words PAGEEND"
	otherLong := "Another long task title on the Tasks page that stays compact while unfocused COMPACTEND"
	a := newTasksModalTestApp(t, 110, 30, longTitle, otherLong)
	useTasksLayout(t, a, "split") // the lanes layout keeps one line per task
	a.ui.page = pageTasks
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	scr := screenText(a)
	if !strings.Contains(scr, "PAGEEND") {
		t.Fatalf("expected focused task on [4] Tasks page to wrap and show PAGEEND:\n%s", scr)
	}
	if strings.Contains(scr, "COMPACTEND") {
		t.Fatalf("expected unfocused task on [4] Tasks page to stay truncated:\n%s", scr)
	}

	// Enter insert mode with `A` and append text so it wraps across lines and cursor stays visible.
	a.HandleKeyForTest(keymap.Key{Name: "A", Rune: 'A'})
	extra := " plus freshly typed text that wraps onto another line LIVEEND"
	for _, r := range extra {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.RenderFrame(&sink)
	scr = screenText(a)
	if !strings.Contains(scr, "PAGEEND") || !strings.Contains(scr, "LIVEEND") {
		t.Fatalf("expected live insert text on [4] Tasks to wrap and show LIVEEND:\n%s", scr)
	}
	cxEnd, cyEnd, visEnd := a.screen.Cursor()
	if !visEnd {
		t.Fatalf("expected visible cursor while editing on [4] Tasks")
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.RenderFrame(&sink)
	cxStart, cyStart, visStart := a.screen.Cursor()
	if !visStart || cyStart != cyEnd || cxStart >= cxEnd {
		t.Fatalf("expected ctrl+a to move cursor to start of current visual line: start=(%d,%d) end=(%d,%d)", cxStart, cyStart, cxEnd, cyEnd)
	}
}

func TestTasksModalMinorModeActionsWork(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 32, "Alpha task", "Beta task")
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.ui.tasksModalOpen() {
		t.Fatalf("expected Tasks modal open")
	}
	// `s` cycles task status (todo -> in_progress) via minor.task!
	a.HandleKeyForTest(keymap.Key{Name: "s", Rune: 's'})
	a.refreshCacheIfNeeded()
	if got := a.ui.cache.tasks[0].StringProp("status"); got != "in_progress" {
		t.Fatalf("expected s in Tasks modal to cycle status to in_progress, got %q", got)
	}
	// `e` opens record edit form for focused task!
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected e in Tasks modal to open edit form, got overlay=%q", a.ui.overlay)
	}
}

func TestAgentsSidebarWrapsFullTaskBodyAndInlineEditRoundTripsBody(t *testing.T) {
	ctx := context.Background()
	longText := "Coordinate all subagents via bright mcp and verify every sidebar wraps the entire task body cleanly SIDEBAREND"
	a := newTasksModalTestApp(t, 160, 36, longText, "Short sibling task")

	// Verify store persisted full text in `body` and ellipsized single-line text in `title`.
	a.refreshCacheIfNeeded()
	tk := a.ui.cache.tasks[0]
	if tk.StringProp("body") != longText {
		t.Fatalf("expected task.body = full text, got %q", tk.StringProp("body"))
	}
	if !strings.HasSuffix(tk.StringProp("title"), "…") || len([]rune(tk.StringProp("title"))) > domain.TaskTitleMaxLen+1 {
		t.Fatalf("expected ellipsized short task.title, got %q", tk.StringProp("title"))
	}

	// Spawn a pane linked to that long-titled task and render [3] Agents with the Pane Context sidebar.
	if _, err := a.mux.Spawn(mux.SpawnOptions{
		ID:      "pane-sidebar-wrap",
		Title:   "Worker",
		Harness: "shell",
		Command: "sh",
		TaskID:  tk.ID,
		Cols:    60,
		Rows:    20,
	}); err != nil {
		t.Fatalf("spawn pane: %v", err)
	}
	if _, err := a.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.NestedPaneNavSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.page = pageAgents
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	scr := screenText(a)
	if !strings.Contains(scr, "ASSOCIATED TASK") {
		t.Fatalf("expected ASSOCIATED TASK sidebar section:\n%s", scr)
	}
	if !strings.Contains(scr, "SIDEBAREND") {
		t.Fatalf("expected Agents sidebar to wrap full task body including SIDEBAREND:\n%s", scr)
	}

	// Inline editing on [4] Tasks loads full `body` (not the ellipsized title), and saving preserves it.
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.HandleKeyForTest(keymap.Key{Name: "A", Rune: 'A'})
	if got := a.tasksFacts().Extra["editText"]; got != longText {
		t.Fatalf("inline edit must load full body, got %q", got)
	}
	for _, r := range " UPDATED" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	saved, err := a.store.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get saved task: %v", err)
	}
	if saved.StringProp("body") != longText+" UPDATED" {
		t.Fatalf("expected updated body persisted, got %q", saved.StringProp("body"))
	}
	if !strings.HasSuffix(saved.StringProp("title"), "…") {
		t.Fatalf("expected ellipsized title after saving long body, got %q", saved.StringProp("title"))
	}
}
