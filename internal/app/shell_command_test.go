package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// stubProgram puts a program that only waits first in PATH, so that a test needs no installed
// one and starts none. It returns the path of the stub.
func stubProgram(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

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
	stubProgram(t, "claude") // task.dispatch_agent starts it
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
		if a.ui.overlay != overlayInput || !a.over.dialogOpen() || dialogTitle(a) != "Run Shell Command" {
			t.Fatalf("page %s: expected `!` to open Run Shell Command input modal, got overlay=%q dialog=%+v", pg, a.ui.overlay, dialogTitle(a))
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
	if !a.ui.tasksModalOpen() {
		t.Fatalf("expected Tasks modal open")
	}
	a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if a.ui.overlay != overlayInput || !a.over.dialogOpen() || dialogTitle(a) != "Run Shell Command" {
		t.Fatalf("Tasks modal: expected `!` to open Run Shell Command modal, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.tasksModalOpen() { // the dialog closes, the Tasks modal under it stays
		t.Fatalf("expected esc esc to go back to the Tasks modal, got overlay=%q", a.ui.overlay)
	}
	a.closeTasksModal()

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
	// Default ui.tasks_stay_on_spawn=true keeps focus on Tasks when launching from Tasks!
	if a.ui.page != pageTasks {
		t.Fatalf("expected default ui.tasks_stay_on_spawn=true to keep focus on Tasks, got %q", a.ui.page)
	}

	// Verify setting ui.tasks_stay_on_spawn=false restores jumping to Agents, and task.dispatch_agent obeys it too!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_stay_on_spawn"}, "value", true)
	a.reloadCache()
	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.page != pageTasks {
		t.Fatalf("expected task.dispatch_agent from Tasks to stay on Tasks when ui.tasks_stay_on_spawn=true, got %q", a.ui.page)
	}
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_stay_on_spawn"}, "value", false)
	a.reloadCache()
	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.page != pageByPane {
		t.Fatalf("expected task.dispatch_agent to jump to Panes when ui.tasks_stay_on_spawn=false, got %q", a.ui.page)
	}
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_stay_on_spawn"}, "value", true)
	a.reloadCache()

	panes := m.List()
	if len(panes) < 1 {
		t.Fatalf("expected at least 1 spawned pane, got %d", len(panes))
	}
	var p mux.PaneInfo
	foundShell := false
	for _, cand := range panes {
		if cand.Harness == "shell" {
			p = cand
			foundShell = true
			break
		}
	}
	if !foundShell {
		t.Fatalf("expected shell pane in %+v", panes)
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
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() || dialogTitle(a) != "Starred CLI Commands" {
		t.Fatalf("expected g ! to open Starred CLI Commands modal, got overlay=%q picker=%q", a.ui.overlay, dialogTitle(a))
	}
	items := pickerItems(a)
	if len(items) != 2 {
		t.Fatalf("expected 1 starred command + 1 save-new item, got %d: %+v", len(items), items)
	}
	if !strings.Contains(items[0].Label, "Run Suite") {
		t.Fatalf("expected first picker item to be Run Suite, got %+v", items[0])
	}
	for _, it := range items {
		if strings.Contains(it.Label, "Unstarred Check") {
			t.Fatalf("unstarred command must NOT appear in Starred CLI Commands modal: %+v", it)
		}
	}

	// 3. Choosing the starred command (Enter) opens a new interactive shell pane titled "Run Suite" and executes it!
	pickFocused(a)
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected picker closed after Enter, got %q", a.ui.overlay)
	}
	if a.ui.page != pageByPane {
		t.Fatalf("expected Panes page focused on new shell pane, got %q", a.ui.page)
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
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() {
		t.Fatalf("expected g ! to work from Tasks page too")
	}
	foundNewlyStarred := false
	for _, it := range pickerItems(a) {
		if strings.Contains(it.Label, "Unstarred Check") {
			foundNewlyStarred = true
		}
	}
	if !foundNewlyStarred {
		t.Fatalf("newly starred command missing from g ! modal: %+v", pickerItems(a))
	}
}

func TestRunShellCommandEnterSubmitsAfterEarlyConsumedPasteEnd(t *testing.T) {
	u := newHub(t, 132, 40)
	// Simulate paste_start in normal mode followed by entering terminal mode before paste_end.
	u.a.HandleKeyForTest(keymap.Key{Name: "paste_start"})
	if !u.a.ui.isPasting() {
		t.Fatal("expected pasting=true after paste_start")
	}
	u.mux.add("pane-term", "Shell", "", "running")
	u.a.ui.attachTerminal("pane-term")
	u.a.HandleKeyForTest(keymap.Key{Name: "paste_end"})
	u.a.ui.detachTerminal()
	if u.a.ui.isPasting() {
		t.Fatal("paste_end consumed in terminal mode left ui.pasting stuck true")
	}

	// Open Run Shell Command (!), type a command, and confirm Enter submits instead of inserting a newline.
	u.a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if u.a.ui.overlay != overlayInput {
		t.Fatalf("expected overlayInput, got %q", u.a.ui.overlay)
	}
	for _, r := range "echo ok" {
		u.a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	u.a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if u.a.ui.overlay != overlayNone {
		t.Fatalf("expected Enter to submit and close Run Shell Command modal, still open: overlay=%q text=%q", u.a.ui.overlay, inputText(t, u.a))
	}

	// Also verify stale paste safety timeout clears a dropped paste_end.
	u.a.HandleKeyForTest(keymap.Key{Name: "paste_start"})
	u.a.ui.pastingAt = time.Now().Add(-5 * time.Second)
	u.a.HandleKeyForTest(keymap.Key{Name: "!", Rune: '!'})
	if u.a.ui.isPasting() {
		t.Fatal("stale pasting state was not cleared after ui.paste_timeout_ms")
	}
}
