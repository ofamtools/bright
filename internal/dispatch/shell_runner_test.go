package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func newShellRunnerTestDispatcher(t *testing.T, withMux bool) (*Dispatcher, *store.Store, *mux.Multiplexer) {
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
	_, err = st.Upsert(ctx, "harness", "shell", map[string]any{
		"title":           "Interactive Shell",
		"binary":          "sh",
		"interactiveArgs": "",
		"batchArgs":       "-c",
	})
	if err != nil {
		t.Fatalf("upsert shell harness: %v", err)
	}
	var m *mux.Multiplexer
	if withMux {
		m = mux.New(nil)
		t.Cleanup(m.StopAll)
	}
	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, m, nil)
	return New(st, cat, m, pipe), st, m
}

func TestContextualCWDPrecedence(t *testing.T) {
	ctx := context.Background()
	_, st, m := newShellRunnerTestDispatcher(t, true)

	explicitDir := t.TempDir()
	livePaneDir := t.TempDir()
	storedPaneDir := t.TempDir()
	taskDir := t.TempDir()
	parentTaskDir := t.TempDir()
	projCwdDir := t.TempDir()
	projPathDir := t.TempDir()
	projDirRecPath := t.TempDir()

	// Create projects covering cwd, path, and linked dir record.
	projCwd, err := st.Create(ctx, "project", "proj-cwd", map[string]any{"title": "Proj CWD", "cwd": projCwdDir})
	if err != nil {
		t.Fatalf("create proj-cwd: %v", err)
	}
	projPath, err := st.Create(ctx, "project", "proj-path", map[string]any{"title": "Proj Path", "path": projPathDir})
	if err != nil {
		t.Fatalf("create proj-path: %v", err)
	}
	projDirOnly, err := st.Create(ctx, "project", "proj-dir", map[string]any{"title": "Proj Dir"})
	if err != nil {
		t.Fatalf("create proj-dir: %v", err)
	}
	dirRec, err := st.Create(ctx, "dir", "dir-1", map[string]any{"title": "Repo", "path": projDirRecPath})
	if err != nil {
		t.Fatalf("create dir: %v", err)
	}
	if _, err := st.Relate(ctx, dirRec.Ref(), EdgeInProject, projDirOnly.Ref(), nil); err != nil {
		t.Fatalf("relate dir to project: %v", err)
	}

	// Create parent + child tasks.
	parentTask, err := st.Create(ctx, "task", "task-parent", map[string]any{
		"title":     "Parent",
		"cwd":       parentTaskDir,
		"projectId": projCwd.ID,
	})
	if err != nil {
		t.Fatalf("create parent task: %v", err)
	}
	childWithCwd, err := st.Create(ctx, "task", "task-child-cwd", map[string]any{
		"title":     "Child With CWD",
		"parentId":  parentTask.ID,
		"cwd":       taskDir,
		"projectId": projCwd.ID,
	})
	if err != nil {
		t.Fatalf("create child task: %v", err)
	}
	childInheritsParent, err := st.Create(ctx, "task", "task-child-inherit", map[string]any{
		"title":    "Child Inherits Parent CWD",
		"parentId": parentTask.ID,
	})
	if err != nil {
		t.Fatalf("create child inherit task: %v", err)
	}
	taskNoCwdProjOnly, err := st.Create(ctx, "task", "task-proj-only", map[string]any{
		"title":     "Task Project Fallback",
		"projectId": projPath.ID,
	})
	if err != nil {
		t.Fatalf("create task-proj-only: %v", err)
	}

	// Create stored pane and a live pane in mux.
	storedPane, err := st.Create(ctx, "pane", "pane-stored", map[string]any{
		"title":  "Stored Pane",
		"cwd":    storedPaneDir,
		"taskId": childWithCwd.ID,
	})
	if err != nil {
		t.Fatalf("create stored pane: %v", err)
	}
	liveInfo, err := m.Spawn(mux.SpawnOptions{
		Title:   "Live Pane",
		Harness: "shell",
		HarnessSpec: &mux.HarnessSpec{
			ID:     "shell",
			Binary: "sh",
		},
		Cwd:    livePaneDir,
		TaskID: childWithCwd.ID,
	})
	if err != nil {
		t.Fatalf("spawn live pane: %v", err)
	}

	// 1. Explicit CWD wins over live pane, task, and project.
	got, src := ResolveContextualCWD(ctx, st, m, explicitDir, liveInfo.ID, childWithCwd.ID, projCwd.ID)
	if got != filepath.Clean(explicitDir) || src != "explicit" {
		t.Fatalf("1. explicit = (%q, %q), want (%q, explicit)", got, src, filepath.Clean(explicitDir))
	}

	// 2a. Live pane CWD wins over task and project.
	got, src = ResolveContextualCWD(ctx, st, m, "", liveInfo.ID, childWithCwd.ID, projCwd.ID)
	if got != filepath.Clean(livePaneDir) || src != "pane" {
		t.Fatalf("2a. live pane = (%q, %q), want (%q, pane)", got, src, filepath.Clean(livePaneDir))
	}

	// 2b. Stored pane CWD wins over task and project when pane is not live.
	got, src = ResolveContextualCWD(ctx, st, m, "", storedPane.ID, childWithCwd.ID, projCwd.ID)
	if got != filepath.Clean(storedPaneDir) || src != "pane" {
		t.Fatalf("2b. stored pane = (%q, %q), want (%q, pane)", got, src, filepath.Clean(storedPaneDir))
	}

	// 3a. Direct task CWD wins over parent task and project.
	got, src = ResolveContextualCWD(ctx, st, m, "", "", childWithCwd.ID, projCwd.ID)
	if got != filepath.Clean(taskDir) || src != "task" {
		t.Fatalf("3a. task = (%q, %q), want (%q, task)", got, src, filepath.Clean(taskDir))
	}

	// 3b. Parent task CWD is inherited when child task has no cwd.
	got, src = ResolveContextualCWD(ctx, st, m, "", "", childInheritsParent.ID, projCwd.ID)
	if got != filepath.Clean(parentTaskDir) || src != "task" {
		t.Fatalf("3b. parent task = (%q, %q), want (%q, task)", got, src, filepath.Clean(parentTaskDir))
	}

	// 4a. Explicit project cwd wins when no explicit/pane/task cwd exists.
	got, src = ResolveContextualCWD(ctx, st, m, "", "", "", projCwd.ID)
	if got != filepath.Clean(projCwdDir) || src != "project" {
		t.Fatalf("4a. project cwd = (%q, %q), want (%q, project)", got, src, filepath.Clean(projCwdDir))
	}

	// 4b. Task linked to project with `path` resolves project path.
	got, src = ResolveContextualCWD(ctx, st, m, "", "", taskNoCwdProjOnly.ID, "")
	if got != filepath.Clean(projPathDir) || src != "project" {
		t.Fatalf("4b. project path via task = (%q, %q), want (%q, project)", got, src, filepath.Clean(projPathDir))
	}

	// 4c. Project with linked `dir` record resolves first dir path.
	got, src = ResolveContextualCWD(ctx, st, m, "", "", "", projDirOnly.ID)
	if got != filepath.Clean(projDirRecPath) || src != "project" {
		t.Fatalf("4c. project dir record = (%q, %q), want (%q, project)", got, src, filepath.Clean(projDirRecPath))
	}

	// 5. os.Getwd() fallback when nothing resolves.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	got, src = ResolveContextualCWD(ctx, st, m, "", "", "", "")
	if got != filepath.Clean(wd) || src != "getwd" {
		t.Fatalf("5. getwd fallback = (%q, %q), want (%q, getwd)", got, src, filepath.Clean(wd))
	}
}

func TestShellRunInteractiveSpawnsPaneAndFocusesAgents(t *testing.T) {
	ctx := context.Background()
	disp, st, m := newShellRunnerTestDispatcher(t, true)
	workDir := t.TempDir()

	proj, err := st.Create(ctx, "project", "proj-sh", map[string]any{"title": "Shell Proj", "cwd": workDir})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	tk, err := st.Create(ctx, "task", "task-sh", map[string]any{"title": "Shell Task", "projectId": proj.ID})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	res, err := disp.DispatchShellRun(ctx, map[string]any{
		"command": "echo SHELL_INTERACTIVE_OK",
		"taskId":  tk.ID,
	})
	if err != nil {
		t.Fatalf("DispatchShellRun interactive: %v", err)
	}
	if res.UIEffect != "focus_agents" {
		t.Fatalf("UIEffect = %q, want focus_agents", res.UIEffect)
	}
	paneRec, ok := res.Done.(domain.Record)
	if !ok || paneRec.Kind != "pane" || paneRec.ID == "" {
		t.Fatalf("expected pane record in Data, got %#v", res.Done)
	}
	if paneRec.StringProp("cwd") != filepath.Clean(workDir) {
		t.Fatalf("pane cwd = %q, want %q", paneRec.StringProp("cwd"), filepath.Clean(workDir))
	}
	if paneRec.StringProp("taskId") != tk.ID {
		t.Fatalf("pane taskId = %q, want %q", paneRec.StringProp("taskId"), tk.ID)
	}
	if res.Meta["outputMode"] != ShellOutputInteractive || res.Meta["cwdSource"] != "project" {
		t.Fatalf("unexpected Meta = %#v", res.Meta)
	}
	if _, live := m.Get(paneRec.ID); !live {
		t.Fatalf("expected live pane %q in mux", paneRec.ID)
	}
}

func TestShellRunTempArtifactCapturesOutputIntoSnippet(t *testing.T) {
	ctx := context.Background()
	disp, st, _ := newShellRunnerTestDispatcher(t, false)
	workDir := t.TempDir()

	proj, _ := st.Create(ctx, "project", "proj-art", map[string]any{"title": "Art Proj", "cwd": workDir})
	tk, _ := st.Create(ctx, "task", "task-art", map[string]any{"title": "Art Task", "projectId": proj.ID})
	pn, _ := st.Create(ctx, "pane", "pane-art", map[string]any{"title": "Art Pane", "cwd": workDir, "taskId": tk.ID})

	var gotCWD, gotCmd string
	restore := SetShellExecRunner(func(ctx context.Context, cwd, command string) (ShellExecResult, error) {
		gotCWD = cwd
		gotCmd = command
		return ShellExecResult{
			Output:   "hello stdout\nwarn stderr\n",
			ExitCode: 2,
			Duration: 42 * time.Millisecond,
		}, nil
	})
	defer restore()

	res, err := disp.DispatchShellRun(ctx, map[string]any{
		"command":    "go test ./...",
		"outputMode": ShellOutputTempArtifact,
		"paneId":     pn.ID,
		"taskId":     tk.ID,
		"projectId":  proj.ID,
	})
	if err != nil {
		t.Fatalf("DispatchShellRun temp_artifact: %v", err)
	}
	if gotCWD != filepath.Clean(workDir) || gotCmd != "go test ./..." {
		t.Fatalf("runner got (%q, %q), want (%q, %q)", gotCWD, gotCmd, filepath.Clean(workDir), "go test ./...")
	}
	snip, ok := res.Done.(domain.Record)
	if !ok || snip.Kind != "snippet" {
		t.Fatalf("expected snippet record, got %#v", res.Done)
	}
	if snip.Title() != "$ go test ./..." {
		t.Fatalf("snippet title = %q, want %q", snip.Title(), "$ go test ./...")
	}
	if snip.StringProp("body") != "hello stdout\nwarn stderr\n" {
		t.Fatalf("snippet body = %q", snip.StringProp("body"))
	}
	if snip.StringProp("cwd") != filepath.Clean(workDir) {
		t.Fatalf("snippet cwd = %q, want %q", snip.StringProp("cwd"), filepath.Clean(workDir))
	}
	if snip.IntProp("exitCode") != 2 {
		t.Fatalf("snippet exitCode = %d, want 2", snip.IntProp("exitCode"))
	}
	if !snip.BoolProp("temporary") {
		t.Fatalf("expected snippet temporary=true")
	}
	if snip.StringProp("taskId") != tk.ID || snip.StringProp("paneId") != pn.ID || snip.StringProp("projectId") != proj.ID {
		t.Fatalf("expected links taskId=%q paneId=%q projectId=%q, got props=%+v", tk.ID, pn.ID, proj.ID, snip.Props)
	}
	// Confirm graph relations exist.
	rels, err := st.Related(ctx, snip.Ref(), "")
	if err != nil {
		t.Fatalf("related: %v", err)
	}
	hasTaskRel, hasProjRel, hasPaneRel := false, false, false
	for _, rel := range rels {
		if rel.Edge == EdgeHasArtifact && (rel.From == tk.Ref() || rel.To == tk.Ref()) {
			hasTaskRel = true
		}
		if rel.Edge == EdgeInProject && (rel.From == proj.Ref() || rel.To == proj.Ref()) {
			hasProjRel = true
		}
		if rel.Edge == "captured_from" && (rel.From == pn.Ref() || rel.To == pn.Ref()) {
			hasPaneRel = true
		}
	}
	if !hasTaskRel || !hasProjRel || !hasPaneRel {
		t.Fatalf("expected task/project/pane relations, got hasTask=%v hasProj=%v hasPane=%v (rels=%+v)", hasTaskRel, hasProjRel, hasPaneRel, rels)
	}
	// Also verify end-to-end execution through Dispatcher.Execute("shell.run", ...).
	execRes, err := disp.Execute(ctx, "shell.run", map[string]any{
		"command":    "echo via-execute",
		"outputMode": ShellOutputTempArtifact,
		"taskId":     tk.ID,
		"projectId":  proj.ID,
	})
	if err != nil {
		t.Fatalf("Execute(shell.run): %v", err)
	}
	if rec, ok := execRes.Data.(domain.Record); !ok || rec.Kind != "snippet" || rec.Title() != "$ echo via-execute" {
		t.Fatalf("expected snippet from Execute(shell.run), got %#v", execRes.Data)
	}
}

func TestShellRunPromptSaveCreatesRunnableSavedCommand(t *testing.T) {
	ctx := context.Background()
	disp, st, _ := newShellRunnerTestDispatcher(t, false)
	workDir := t.TempDir()

	proj, _ := st.Create(ctx, "project", "proj-cmd", map[string]any{"title": "Cmd Proj", "cwd": workDir})
	tk, _ := st.Create(ctx, "task", "task-cmd", map[string]any{"title": "Cmd Task", "projectId": proj.ID})

	restore := SetShellExecRunner(func(ctx context.Context, cwd, command string) (ShellExecResult, error) {
		return ShellExecResult{Output: "ok\n", ExitCode: 0, Duration: 15 * time.Millisecond}, nil
	})
	defer restore()

	res, err := disp.DispatchShellRun(ctx, map[string]any{
		"command":    "git status -sb",
		"title":      "Git Status Short",
		"outputMode": ShellOutputPromptSave,
		"taskId":     tk.ID,
		"projectId":  proj.ID,
	})
	if err != nil {
		t.Fatalf("DispatchShellRun prompt_save: %v", err)
	}
	cmdRec, ok := res.Done.(domain.Record)
	if !ok || cmdRec.Kind != "command" {
		t.Fatalf("expected command record, got %#v", res.Done)
	}
	if cmdRec.Title() != "Git Status Short" || cmdRec.StringProp("command") != "git status -sb" {
		t.Fatalf("unexpected command record props: %+v", cmdRec.Props)
	}
	if cmdRec.StringProp("cwd") != filepath.Clean(workDir) {
		t.Fatalf("command cwd = %q, want %q", cmdRec.StringProp("cwd"), filepath.Clean(workDir))
	}
	if !slices.Contains(cmdRec.Tags(), "saved-cmd") {
		t.Fatalf("expected saved-cmd tag, got %v", cmdRec.Tags())
	}
	if cmdRec.StringProp("taskId") != tk.ID || cmdRec.StringProp("projectId") != proj.ID {
		t.Fatalf("expected taskId=%q and projectId=%q, got %+v", tk.ID, proj.ID, cmdRec.Props)
	}

	// Verify it is immediately runnable via command.run!
	runRes, err := disp.Execute(ctx, "command.run", map[string]any{"id": cmdRec.ID})
	if err != nil {
		t.Fatalf("command.run on saved command failed: %v", err)
	}
	if runPane, ok := runRes.Data.(domain.Record); !ok || runPane.Kind != "pane" {
		t.Fatalf("expected pane from command.run, got %#v", runRes.Data)
	}
}

func TestShellRunDefaultSettingAndNoExecAndErrors(t *testing.T) {
	ctx := context.Background()
	disp, st, _ := newShellRunnerTestDispatcher(t, false)
	t.Setenv("MABUCHII_NO_EXEC", "1")

	// Set setting:shell.default_output_mode = temp_artifact.
	if _, err := st.Upsert(ctx, "setting", SettingShellDefaultOutputMode, map[string]any{
		"title": "Shell Default Output Mode",
		"value": ShellOutputTempArtifact,
	}); err != nil {
		t.Fatalf("upsert setting: %v", err)
	}

	// Without explicit outputMode, setting controls mode, and MABUCHII_NO_EXEC=1 avoids subprocesses.
	res, err := disp.DispatchShellRun(ctx, map[string]any{
		"command": "rm -rf /should-never-run",
	})
	if err != nil {
		t.Fatalf("DispatchShellRun with setting + MABUCHII_NO_EXEC: %v", err)
	}
	snip, ok := res.Done.(domain.Record)
	if !ok || snip.Kind != "snippet" {
		t.Fatalf("expected snippet from setting default, got %#v", res.Done)
	}
	if !strings.Contains(snip.StringProp("body"), "MABUCHII_NO_EXEC=1") {
		t.Fatalf("expected MABUCHII_NO_EXEC marker in body, got %q", snip.StringProp("body"))
	}

	// Empty command errors in headless mode.
	if _, err := disp.DispatchShellRun(ctx, map[string]any{}); err == nil {
		t.Fatalf("expected error for empty command")
	}

	// Unsupported outputMode errors.
	if _, err := disp.DispatchShellRun(ctx, map[string]any{"command": "echo hi", "outputMode": "bogus"}); err == nil {
		t.Fatalf("expected error for unsupported outputMode")
	}

	// Runner error propagates cleanly.
	restore := SetShellExecRunner(func(ctx context.Context, cwd, command string) (ShellExecResult, error) {
		return ShellExecResult{}, errors.New("boom")
	})
	defer restore()
	if _, err := disp.DispatchShellRun(ctx, map[string]any{"command": "echo hi", "outputMode": ShellOutputTempArtifact}); err == nil {
		t.Fatalf("expected runner error to propagate")
	}
}
