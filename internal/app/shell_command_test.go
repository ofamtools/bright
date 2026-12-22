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
	a.ui.taskIdx = 0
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
	a.ui.composerProfileID = "shell-local"
	a.ui.composerTaskID = tk.ID
	a.refreshCacheIfNeeded()

	a.ui.composerBuf.Set("echo FEED_SHELL_SUBMITTED_77")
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
