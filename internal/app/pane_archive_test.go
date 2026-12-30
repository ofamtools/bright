package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/store"
)

func newPaneArchiveTestApp(t *testing.T) (*App, *store.Store, *mux.Multiplexer) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.PanesReplacesAgentsSetting}, "value", false); err != nil {
		t.Fatalf("disable panes_replaces_agents: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(func() { m.StopAll() })

	disp := dispatch.New(st, cat, m, nil)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Dispatcher: disp,
	})
	t.Cleanup(func() {
		a.StopPaneArchiver()
	})
	a.reloadCache()
	return a, st, m
}

func spawnTestLivePane(t *testing.T, a *App, st *store.Store, m *mux.Multiplexer, title, cwd, taskID string) mux.PaneInfo {
	t.Helper()
	info, err := m.Spawn(mux.SpawnOptions{
		Title:   title,
		Harness: "shell",
		Command: "sleep 30",
		Cwd:     cwd,
		TaskID:  taskID,
	})
	if err != nil {
		t.Fatalf("mux spawn: %v", err)
	}
	props := map[string]any{
		"title":     title,
		"harness":   "shell",
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
		"taskId":    taskID,
	}
	if _, err := st.Upsert(context.Background(), "pane", info.ID, props); err != nil {
		t.Fatalf("upsert pane: %v", err)
	}
	a.reloadCache()
	return info
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestPaneArchivePendingAndUndoCancelsKillAndRestores(t *testing.T) {
	a, st, m := newPaneArchiveTestApp(t)
	a.setPaneArchiveDelayOverride(400 * time.Millisecond)

	cwd := t.TempDir()
	p1 := spawnTestLivePane(t, a, st, m, "Builder", cwd, "")
	p2 := spawnTestLivePane(t, a, st, m, "Reviewer", cwd, "")

	a.switchPage(pageAgents)
	a.tell(pageAgents, agents.Jump(p2.ID))

	handled, err := a.HandleSafePaneArchive("record.delete", map[string]any{"kind": "pane", "id": p2.ID})
	if err != nil || !handled {
		t.Fatalf("HandleSafePaneArchive(record.delete): handled=%v err=%v", handled, err)
	}

	// Pending state: hidden on Agents, marked archived/pendingArchive in store, PTY STILL ALIVE, status banner set.
	if !a.IsPanePendingArchive(p2.ID) {
		t.Fatalf("expected %s to be pending archive", p2.ID)
	}
	if !strings.Contains(a.ui.statusMsg, "Archived Reviewer") || !strings.Contains(a.ui.statusMsg, "press u to undo") {
		t.Fatalf("unexpected archive status banner: %q", a.ui.statusMsg)
	}
	if info, ok := m.Get(p2.ID); !ok || info.Status == "exited" {
		t.Fatalf("PTY must remain alive during grace window, got ok=%v status=%q", ok, info.Status)
	}
	f := a.agentsFacts()
	if f.Focused.ID != p1.ID {
		t.Fatalf("pending-archive pane %s must be hidden from Agents, got focused=%s", p2.ID, f.Focused.ID)
	}

	// Press u (`record.undo`) before expiry: cancels timer, unarchives record, focuses p2 back!
	undone, err := a.HandleSafePaneArchive("record.undo", nil)
	if err != nil || !undone {
		t.Fatalf("HandleSafePaneArchive(record.undo): handled=%v err=%v", undone, err)
	}
	if a.IsPanePendingArchive(p2.ID) || a.HasPendingPaneArchive() {
		t.Fatalf("undo must clear pending archive state")
	}
	if a.ui.statusMsg != "Restored Reviewer" {
		t.Fatalf("restore status = %q, want %q", a.ui.statusMsg, "Restored Reviewer")
	}
	rec, err := st.Get(context.Background(), domain.Ref{Kind: "pane", ID: p2.ID})
	if err != nil {
		t.Fatalf("get restored pane: %v", err)
	}
	if rec.BoolProp("archived") || rec.BoolProp("pendingArchive") {
		t.Fatalf("restored pane must have archived=false & pendingArchive=false, got %+v", rec.Props)
	}
	if f := a.agentsFacts(); f.Focused.ID != p2.ID {
		t.Fatalf("undo must focus restored pane %s, got %s", p2.ID, f.Focused.ID)
	}

	// Wait past the original 400ms delay and confirm the PTY was NOT killed!
	time.Sleep(480 * time.Millisecond)
	if info, ok := m.Get(p2.ID); !ok || info.Status == "exited" {
		t.Fatalf("cancelled timer must not kill PTY, got ok=%v status=%q", ok, info.Status)
	}
}

func TestPaneArchiveTimerExpiryStopsPTYAndArchives(t *testing.T) {
	a, st, m := newPaneArchiveTestApp(t)
	a.setPaneArchiveDelayOverride(25 * time.Millisecond)

	p1 := spawnTestLivePane(t, a, st, m, "Ephemeral", t.TempDir(), "")
	a.switchPage(pageAgents)
	a.tell(pageAgents, agents.Jump(p1.ID))

	handled, err := a.HandleSafePaneArchive("pane.stop", map[string]any{"id": p1.ID})
	if err != nil || !handled {
		t.Fatalf("HandleSafePaneArchive(pane.stop): handled=%v err=%v", handled, err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		if a.IsPanePendingArchive(p1.ID) {
			return false
		}
		info, ok := m.Get(p1.ID)
		if ok && info.Status != "exited" {
			return false
		}
		rec, err := st.Get(context.Background(), domain.Ref{Kind: "pane", ID: p1.ID})
		return err == nil && rec.BoolProp("archived") && !rec.BoolProp("pendingArchive")
	}, "timer expiry to stop PTY and archive record")
}

func TestPaneArchiveOptOutZeroStopsImmediately(t *testing.T) {
	a, st, m := newPaneArchiveTestApp(t)
	a.setPaneArchiveDelayOverride(25 * time.Millisecond)
	if _, err := st.Upsert(context.Background(), "setting", "ui.pane_safe_archive_sec", map[string]any{"value": 0}); err != nil {
		t.Fatalf("set opt-out: %v", err)
	}
	a.reloadCache()

	p1 := spawnTestLivePane(t, a, st, m, "Immediate", t.TempDir(), "")
	a.switchPage(pageAgents)
	a.tell(pageAgents, agents.Jump(p1.ID))

	handled, err := a.HandleSafePaneArchive("record.delete", map[string]any{"kind": "pane", "id": p1.ID})
	if err != nil {
		t.Fatalf("HandleSafePaneArchive error: %v", err)
	}
	if handled {
		t.Fatalf("ui.pane_safe_archive_sec=0 must opt out (handled=false)")
	}
	if a.HasPendingPaneArchive() {
		t.Fatalf("opt-out must not schedule any pending archive")
	}
}

func TestCompanionPaneCwdResolutionAndEditorFallback(t *testing.T) {
	a, st, m := newPaneArchiveTestApp(t)
	ctx := context.Background()

	paneDir := t.TempDir()
	taskDir := t.TempDir()
	projDir := t.TempDir()

	proj, err := st.Create(ctx, "project", "proj-cwd", map[string]any{
		"title": "Alpha",
		"cwd":   projDir,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	taskWithCwd, err := st.Create(ctx, "task", "task-with-cwd", map[string]any{
		"title":     "Task With CWD",
		"cwd":       taskDir,
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("create taskWithCwd: %v", err)
	}
	taskNoCwd, err := st.Create(ctx, "task", "task-no-cwd", map[string]any{
		"title": "Task Project Fallback",
	})
	if err != nil {
		t.Fatalf("create taskNoCwd: %v", err)
	}
	if _, err := st.Relate(ctx, taskNoCwd.Ref(), "in_project", proj.Ref(), nil); err != nil {
		t.Fatalf("relate task->project: %v", err)
	}
	livePane := spawnTestLivePane(t, a, st, m, "Agent", paneDir, taskWithCwd.ID)
	a.reloadCache()

	// 1. Focused live pane CWD wins over task CWD and project CWD.
	parentID, tid, _, gotCwd := a.resolveCompanionContext(domain.Record{Kind: "pane", ID: livePane.ID})
	if parentID != livePane.ID || tid != taskWithCwd.ID || gotCwd != paneDir {
		t.Fatalf("pane precedence: got parent=%q task=%q cwd=%q, want %q %q %q", parentID, tid, gotCwd, livePane.ID, taskWithCwd.ID, paneDir)
	}

	// 2. Focused task CWD wins over project CWD.
	_, tid, _, gotCwd = a.resolveCompanionContext(taskWithCwd)
	if tid != taskWithCwd.ID || gotCwd != taskDir {
		t.Fatalf("task precedence: got task=%q cwd=%q, want %q %q", tid, gotCwd, taskWithCwd.ID, taskDir)
	}

	// 3. Linked project CWD when task has no CWD.
	_, tid, pid, gotCwd := a.resolveCompanionContext(taskNoCwd)
	if tid != taskNoCwd.ID || pid != proj.ID || gotCwd != projDir {
		t.Fatalf("project precedence: got task=%q proj=%q cwd=%q, want %q %q %q", tid, pid, gotCwd, taskNoCwd.ID, proj.ID, projDir)
	}

	// 4. Current working directory fallback when nothing has a CWD.
	wd, _ := os.Getwd()
	_, _, _, gotCwd = a.resolveCompanionContext(domain.Record{Kind: "task", ID: "task-orphan"})
	if filepath.Clean(gotCwd) != filepath.Clean(wd) {
		t.Fatalf("cwd fallback: got %q, want %q", gotCwd, wd)
	}

	// 5. $EDITOR resolution fallback chain: $EDITOR -> nvim -> vim -> vi.
	if got := resolveCompanionEditor(func(string) string { return "hx" }, nil); got != "hx" {
		t.Fatalf("expected $EDITOR=hx, got %q", got)
	}
	if got := resolveCompanionEditor(func(string) string { return "" }, func(name string) (string, error) {
		if name == "vim" {
			return "/usr/bin/vim", nil
		}
		return "", errors.New("not found")
	}); got != "vim" {
		t.Fatalf("expected fallback vim, got %q", got)
	}
	if got := resolveCompanionEditor(func(string) string { return "" }, func(string) (string, error) {
		return "", errors.New("not found")
	}); got != "vi" {
		t.Fatalf("expected final fallback vi, got %q", got)
	}
}

func TestCompanionPaneSpawnsChildShellAndEditor(t *testing.T) {
	a, st, m := newPaneArchiveTestApp(t)
	paneDir := t.TempDir()
	parent := spawnTestLivePane(t, a, st, m, "Claude", paneDir, "")
	a.switchPage(pageAgents)
	a.tell(pageAgents, agents.Jump(parent.ID))

	// Spawn companion shell via public SpawnCompanionPane(false).
	resSh, err := a.SpawnCompanionPane(false)
	if err != nil {
		t.Fatalf("SpawnCompanionPane(false): %v", err)
	}
	shRec, ok := resSh.Done.(domain.Record)
	if !ok || shRec.ID == "" {
		t.Fatalf("expected pane record from SpawnCompanionPane(false), got %+v", resSh)
	}
	if shRec.StringProp("parentId") != parent.ID || shRec.StringProp("harness") != "shell" || shRec.StringProp("cwd") != paneDir {
		t.Fatalf("companion shell props mismatch: %+v", shRec.Props)
	}
	if _, live := m.Get(shRec.ID); !live {
		t.Fatalf("companion shell %s must be live in mux", shRec.ID)
	}

	// Spawn companion $EDITOR (use fast harmless command in $EDITOR for test determinism).
	t.Setenv("EDITOR", "sleep 30")
	a.tell(pageAgents, agents.Jump(parent.ID))
	a.ui.detachTerminal()

	resEd, err := a.SpawnCompanionPane(true)
	if err != nil {
		t.Fatalf("SpawnCompanionPane(true): %v", err)
	}
	edRec, ok := resEd.Done.(domain.Record)
	if !ok || edRec.ID == "" {
		t.Fatalf("expected pane record from SpawnCompanionPane(true), got %+v", resEd)
	}
	if edRec.StringProp("parentId") != parent.ID || edRec.StringProp("cwd") != paneDir || !strings.Contains(edRec.StringProp("command"), "sleep 30") {
		t.Fatalf("companion editor props mismatch: %+v", edRec.Props)
	}
	if kids := a.childPanesFor(parent.ID); len(kids) != 2 {
		t.Fatalf("expected 2 child companion panes linked to %s, got %d", parent.ID, len(kids))
	}
}
