package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page/tasks"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func newRealShellTestApp(t *testing.T) (*App, *store.Store, *mux.Multiplexer) {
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
	// Use fast POSIX sh for deterministic PTY timing across environments.
	_, err = st.Upsert(ctx, "harness", "shell", map[string]any{
		"title":           "Interactive Shell",
		"binary":          "sh",
		"interactiveArgs": "",
		"batchArgs":       "-c",
	})
	if err != nil {
		t.Fatalf("configure test shell harness: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(140, 42)
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	return a, st, m
}

func TestBangBindingOpensShellModalFromAnyPageAndRunsCommand(t *testing.T) {
	ctx := context.Background()
	a, st, m := newRealShellTestApp(t)

	tk, err := st.Create(ctx, "task", "tk-shell-bang", map[string]any{
		"title":  "Run Shell From Tasks",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	a.refreshCacheIfNeeded()

	// Verify `!` works from multiple pages (Focus, Feed, Data).
	for _, pg := range []pageID{pageFocus, pageFeed, pageData} {
		a.ui.page = pg
		a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
		if a.ui.overlay != overlayInput || a.ui.dialog == nil || a.ui.dialog.title != "Run Shell Command" {
			t.Fatalf("page %s: expected `!` to open Run Shell Command input modal, got overlay=%q dialog=%+v", pg, a.ui.overlay, a.ui.dialog)
		}
		// Close modal (Esc -> normal, Esc -> close).
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		if a.ui.overlay != overlayNone {
			t.Fatalf("page %s: expected esc esc to close modal, got %q", pg, a.ui.overlay)
		}
	}

	// Verify `!` also works inside Tasks modal (`T`).
	a.ui.page = pageTasks
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.tasksModalOpen() {
		t.Fatalf("expected Tasks modal open")
	}
	a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if a.ui.overlay != overlayInput || a.ui.dialog == nil || a.ui.dialog.title != "Run Shell Command" {
		t.Fatalf("Tasks modal: expected `!` to open Run Shell Command modal, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// From Tasks page focused on tk, press `!`, type a CLI command, press Enter!
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if a.ui.overlay != overlayInput || !a.ui.overlayInsert {
		t.Fatalf("expected overlayInput in insert mode, got overlay=%q insert=%v", a.ui.overlay, a.ui.overlayInsert)
	}
	cmd := "echo BANG_MODAL_RAN_99"
	for _, r := range cmd {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	if a.ui.overlay != overlayNone {
		t.Fatalf("expected modal closed after Enter, got %q", a.ui.overlay)
	}
	if a.ui.page != pageAgents {
		t.Fatalf("expected Enter in Run Shell Command modal to switch to Agents page, got %q", a.ui.page)
	}

	panes := m.List()
	if len(panes) != 1 {
		t.Fatalf("expected 1 spawned shell pane, got %d", len(panes))
	}
	p := panes[0]
	if p.Harness != "shell" {
		t.Fatalf("expected harness=shell, got %q", p.Harness)
	}
	if p.TaskID != tk.ID {
		t.Fatalf("expected shell pane linked to focused task %q, got %q", tk.ID, p.TaskID)
	}

	deadline := time.Now().Add(4 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText(p.ID)
		last = txt
		if strings.Contains(txt, "BANG_MODAL_RAN_99") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(last, "BANG_MODAL_RAN_99") {
		t.Fatalf("new shell pane did not execute submitted command; last snapshot:\n%s", last)
	}
	cur, _ := m.Get(p.ID)
	if !cur.Alive {
		t.Fatalf("expected shell pane to remain alive after running command")
	}
}

func TestFeedInteractiveShellProfileSubmitsPromptCommand(t *testing.T) {
	ctx := context.Background()
	a, st, m := newRealShellTestApp(t)

	tk, err := st.Create(ctx, "task", "tk-feed-shell", map[string]any{
		"title":  "Feed Shell Task",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	a.ui.page = pageFeed
	a.composer.SetProfile("shell-local")
	a.composer.SetTask(tk.ID)
	a.refreshCacheIfNeeded()

	a.composer.Set("echo FEED_SHELL_SUBMITTED_77")
	a.submitFeedPrompt()

	panes := m.List()
	if len(panes) != 1 {
		t.Fatalf("expected 1 spawned shell pane from Feed, got %d", len(panes))
	}
	p := panes[0]
	if p.Harness != "shell" {
		t.Fatalf("expected harness=shell, got %q", p.Harness)
	}

	// Ensure task tree markdown was NOT appended to the shell command turn prompt!
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": p.ID}})
	if err != nil || len(turns) != 1 {
		t.Fatalf("expected 1 recorded turn for shell pane, got len=%d err=%v", len(turns), err)
	}
	if got := turns[0].StringProp("prompt"); got != "echo FEED_SHELL_SUBMITTED_77" {
		t.Fatalf("shell turn prompt = %q, must not have task-tree prose appended", got)
	}

	deadline := time.Now().Add(4 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText(p.ID)
		last = txt
		if strings.Contains(txt, "FEED_SHELL_SUBMITTED_77") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(last, "FEED_SHELL_SUBMITTED_77") {
		t.Fatalf("Interactive Shell profile on Feed did not execute prompt command; last snapshot:\n%s", last)
	}
}

func TestSavedCLICommandsStarredModalOpensNewShellAndRunsCommand(t *testing.T) {
	ctx := context.Background()
	a, st, m := newRealShellTestApp(t)

	// 1. Save two CLI commands: one unstarred, one starred.
	unstarredRes, err := a.dispatcher.Execute(ctx, "command.create", map[string]any{
		"title":   "Unstarred Check",
		"command": "echo SHOULD_NOT_SHOW_YET",
		"starred": false,
	})
	if err != nil {
		t.Fatalf("create unstarred command: %v", err)
	}
	unstarredRec := unstarredRes.Data.(domain.Record)

	_, err = a.dispatcher.Execute(ctx, "command.create", map[string]any{
		"title":   "Run Suite",
		"command": "echo STARRED_SAVED_CMD_88",
		"starred": true,
	})
	if err != nil {
		t.Fatalf("create starred command: %v", err)
	}

	// 2. Press universal `g !` from Focus page -> modal shows ONLY starred commands (+ Save new).
	a.ui.page = pageFocus
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if a.ui.overlay != overlayPicker || a.ui.picker == nil || a.ui.picker.title != "Starred CLI Commands" {
		t.Fatalf("expected g ! to open Starred CLI Commands modal, got overlay=%q picker=%+v", a.ui.overlay, a.ui.picker)
	}
	if len(a.ui.picker.items) != 2 {
		t.Fatalf("expected 1 starred command + 1 save-new item, got %d: %+v", len(a.ui.picker.items), a.ui.picker.items)
	}
	if !strings.Contains(a.ui.picker.items[0].label, "Run Suite") {
		t.Fatalf("expected first picker item to be Run Suite, got %+v", a.ui.picker.items[0])
	}
	for _, it := range a.ui.picker.items {
		if strings.Contains(it.label, "Unstarred Check") {
			t.Fatalf("unstarred command must NOT appear in Starred CLI Commands modal: %+v", it)
		}
	}

	// 3. Choosing the starred command (Enter) opens a new interactive shell pane titled "Run Suite" and executes it!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected picker closed after Enter, got %q", a.ui.overlay)
	}
	if a.ui.page != pageAgents {
		t.Fatalf("expected Agents page focused on new shell pane, got %q", a.ui.page)
	}
	panes := m.List()
	if len(panes) != 1 {
		t.Fatalf("expected 1 spawned shell pane, got %d", len(panes))
	}
	p := panes[0]
	if p.Harness != "shell" || p.Title != "Run Suite" {
		t.Fatalf("expected shell pane titled 'Run Suite', got harness=%q title=%q", p.Harness, p.Title)
	}
	deadline := time.Now().Add(4 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText(p.ID)
		last = txt
		if strings.Contains(txt, "STARRED_SAVED_CMD_88") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(last, "STARRED_SAVED_CMD_88") {
		t.Fatalf("starred saved command did not run in new shell pane; last snapshot:\n%s", last)
	}

	// 4. Starring the previously unstarred command via universal `*` (`record.toggle_star`) makes it appear in `g !`!
	if _, err := a.dispatcher.Execute(ctx, "record.toggle_star", map[string]any{"kind": "command", "id": unstarredRec.ID}); err != nil {
		t.Fatalf("toggle_star on command: %v", err)
	}
	if updated, err := st.Get(ctx, unstarredRec.Ref()); err != nil || !updated.BoolProp("starred") {
		t.Fatalf("expected command starred=true after toggle_star, got rec=%+v err=%v", updated, err)
	}
	a.ui.page = pageTasks
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if a.ui.overlay != overlayPicker || a.ui.picker == nil {
		t.Fatalf("expected g ! to work from Tasks page too")
	}
	foundNewlyStarred := false
	for _, it := range a.ui.picker.items {
		if strings.Contains(it.label, "Unstarred Check") {
			foundNewlyStarred = true
		}
	}
	if !foundNewlyStarred {
		t.Fatalf("newly starred command missing from g ! modal: %+v", a.ui.picker.items)
	}
}
