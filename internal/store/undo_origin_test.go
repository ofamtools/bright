package store

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoOriginStampingCoversAllSurfaces(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// 1. User via TUI
	tuiCtx := ByUser(actionhistory.WithSurface(ctx, "tui"))
	if _, err := st.Create(tuiCtx, "task", "t-tui", map[string]any{"title": "TUI task"}); err != nil {
		t.Fatalf("create tui: %v", err)
	}
	// 2. User via Web UI
	webCtx := ByUser(actionhistory.WithSurface(domain.WithOrigin(ctx, domain.OriginWebPage), "web"))
	if _, err := st.Create(webCtx, "task", "t-web", map[string]any{"title": "Web task"}); err != nil {
		t.Fatalf("create web: %v", err)
	}
	// 3. Agent with caller pane
	agentCtx, scope := callerpane.In(ByAgent(actionhistory.WithSurface(ctx, "mcp")), "pane-agent-1")
	if _, err := st.Create(agentCtx, "task", "t-agent", map[string]any{"title": "Agent task"}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	scope.CloseAll()
	// 4. Non-agent CLI
	cliCtx := ByAgent(actionhistory.WithSurface(ctx, "cli"))
	if _, err := st.Create(cliCtx, "task", "t-cli", map[string]any{"title": "CLI task"}); err != nil {
		t.Fatalf("create cli: %v", err)
	}
	// 5. Non-agent MCP
	mcpCtx := ByAgent(actionhistory.WithSurface(ctx, "mcp"))
	if _, err := st.Create(mcpCtx, "task", "t-mcp", map[string]any{"title": "MCP task"}); err != nil {
		t.Fatalf("create mcp: %v", err)
	}
	// 6. Pipeline
	pipeCtx := domain.WithBackgroundOrigin(ctx, "Pipeline")
	if _, err := st.Create(pipeCtx, "task", "t-pipe", map[string]any{"title": "Pipeline task"}); err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	// 7. System (Daemon / Schedule / app.send)
	sysCtx := domain.WithBackgroundOrigin(ctx, "Daemon")
	if _, err := st.Create(sysCtx, "task", "t-sys", map[string]any{"title": "Daemon task"}); err != nil {
		t.Fatalf("create daemon: %v", err)
	}
	appSendCtx := domain.WithOrigin(ctx, "app.send")
	if _, err := st.Create(appSendCtx, "task", "t-appsend", map[string]any{"title": "app.send task"}); err != nil {
		t.Fatalf("create app.send: %v", err)
	}
	// 8. Bare untagged context (must resolve to system, never user!)
	if _, err := st.Create(ctx, "run", "r-bare", map[string]any{"title": "Bare run"}); err != nil {
		t.Fatalf("create bare: %v", err)
	}
	// 9. Explicit TUI surface without ByAgent or background origin
	tuiSurfaceCtx := actionhistory.WithSurface(ctx, "tui")
	if _, err := st.Create(tuiSurfaceCtx, "task", "t-surface-tui", map[string]any{"title": "Surface TUI"}); err != nil {
		t.Fatalf("create surface tui: %v", err)
	}
	// 10. TUI surface overridden by ByAgent must NOT be user
	agentOnTUICtx := ByAgent(actionhistory.WithSurface(ctx, "tui"))
	if _, err := st.Create(agentOnTUICtx, "task", "t-agent-tui", map[string]any{"title": "Agent on TUI"}); err != nil {
		t.Fatalf("create agent on tui: %v", err)
	}

	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree: %v", err)
	}
	got := map[string]domain.UndoNode{}
	for _, n := range tree.Nodes {
		got[n.Ref.ID] = n
	}

	cases := []struct {
		id     string
		origin string
		detail string
		isUser bool
	}{
		{"t-tui", domain.MutationOriginUser, "tui", true},
		{"t-web", domain.MutationOriginUser, "web", true},
		{"t-agent", domain.MutationOriginAgent, "pane-agent-1", false},
		{"t-cli", domain.MutationOriginCLI, "", false},
		{"t-mcp", domain.MutationOriginMCP, "", false},
		{"t-pipe", domain.MutationOriginPipeline, "Pipeline", false},
		{"t-sys", domain.MutationOriginSystem, "Daemon", false},
		{"t-appsend", domain.MutationOriginSystem, "app.send", false},
		{"r-bare", domain.MutationOriginSystem, "", false},
		{"t-surface-tui", domain.MutationOriginUser, "tui", true},
		{"t-agent-tui", domain.MutationOriginAgent, "tui", false},
	}
	for _, tc := range cases {
		n, ok := got[tc.id]
		if !ok {
			t.Fatalf("missing undo node for %s", tc.id)
		}
		if n.Origin != tc.origin || n.OriginDetail != tc.detail || n.IsUserTriggered() != tc.isUser {
			t.Errorf("%s: got origin=%q detail=%q isUser=%v, want origin=%q detail=%q isUser=%v",
				tc.id, n.Origin, n.OriginDetail, n.IsUserTriggered(), tc.origin, tc.detail, tc.isUser)
		}
	}
}

func TestUndoSkipsInterleavedNonUserAndKeepsAgentEditsIntact(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	userCtx := ByUser(actionhistory.WithSurface(ctx, "tui"))
	agentCtx := ByAgent(actionhistory.WithSurface(ctx, "mcp"))
	sysCtx := domain.WithBackgroundOrigin(ctx, "Schedule")

	// U0: user creates task
	tk, err := st.Create(userCtx, "task", "task-interleaved", map[string]any{"title": "Initial", "status": "todo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// U1: user renames title
	if _, err := st.SetProperty(userCtx, tk.Ref(), "title", "User Renamed"); err != nil {
		t.Fatalf("user rename: %v", err)
	}
	// A1: agent updates status on the SAME task
	if _, err := st.SetProperty(agentCtx, tk.Ref(), "status", "doing"); err != nil {
		t.Fatalf("agent status: %v", err)
	}
	// S1: system creates another task
	if _, err := st.Create(sysCtx, "task", "task-sys", map[string]any{"title": "Scheduled"}); err != nil {
		t.Fatalf("sys create: %v", err)
	}

	// Undo #1 (default undo.user_only=true): must revert ONLY U1 (title -> "Initial") while keeping A1 (status="doing") and S1 intact!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo #1: %v", err)
	}
	rec, err := st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if rec.Title() != "Initial" {
		t.Fatalf("after undo #1 title = %q, want Initial", rec.Title())
	}
	if rec.StringProp("status") != "doing" {
		t.Fatalf("after undo #1 agent status was disturbed: got %q, want doing", rec.StringProp("status"))
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "task-sys"}); err != nil {
		t.Fatalf("system task should remain intact after user undo: %v", err)
	}

	// Undo #2: must move to previous user change U0 (delete task-interleaved), still keeping task-sys!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo #2: %v", err)
	}
	if _, err := st.Get(ctx, tk.Ref()); err == nil {
		t.Fatalf("expected task-interleaved removed after undo #2")
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "task-sys"}); err != nil {
		t.Fatalf("system task should still remain intact after undo #2: %v", err)
	}

	// Undo #3: only non-user changes remain -> clear guidance mentioning record.undo_other.
	if _, err := st.Undo(ctx); err == nil || !strings.Contains(err.Error(), "record.undo_other") {
		t.Fatalf("undo #3 err = %v, want error mentioning record.undo_other", err)
	}
}

func TestUndoOtherRevertsNonUserAndSupportsOriginFilter(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	userCtx := ByUser(actionhistory.WithSurface(ctx, "tui"))
	agentCtx := ByAgent(actionhistory.WithSurface(ctx, "mcp"))
	pipeCtx := domain.WithBackgroundOrigin(ctx, "Pipeline")

	// U1: user creates task
	tk, err := st.Create(userCtx, "task", "task-mix", map[string]any{"title": "Start", "status": "todo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// P1: pipeline creates task-pipe
	if _, err := st.Create(pipeCtx, "task", "task-pipe", map[string]any{"title": "From Pipeline"}); err != nil {
		t.Fatalf("pipeline create: %v", err)
	}
	// A1: agent updates status
	if _, err := st.SetProperty(agentCtx, tk.Ref(), "status", "doing"); err != nil {
		t.Fatalf("agent status: %v", err)
	}
	// U2: user edits title ABOVE non-user edits
	if _, err := st.SetProperty(userCtx, tk.Ref(), "title", "Final Title"); err != nil {
		t.Fatalf("user title: %v", err)
	}

	// Invalid origin filter is rejected cleanly.
	if _, err := st.UndoOther(ctx, "user"); err == nil {
		t.Fatal("expected error for origin=user in UndoOther")
	}

	// UndoOther with origin="pipeline": reverts P1 while keeping U2 and A1 untouched!
	if _, err := st.UndoOther(ctx, domain.MutationOriginPipeline); err != nil {
		t.Fatalf("UndoOther(pipeline): %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "task-pipe"}); err == nil {
		t.Fatal("expected pipeline task removed by UndoOther(pipeline)")
	}
	got, err := st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get task-mix: %v", err)
	}
	if got.Title() != "Final Title" || got.StringProp("status") != "doing" {
		t.Fatalf("after UndoOther(pipeline) got title=%q status=%q, want Final Title/doing", got.Title(), got.StringProp("status"))
	}

	// UndoOther with empty origin: reverts A1 (agent status) while keeping U2 ("Final Title") intact!
	if _, err := st.UndoOther(ctx, ""); err != nil {
		t.Fatalf("UndoOther(): %v", err)
	}
	got, err = st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get task-mix: %v", err)
	}
	if got.Title() != "Final Title" || got.StringProp("status") != "todo" {
		t.Fatalf("after UndoOther() got title=%q status=%q, want Final Title/todo", got.Title(), got.StringProp("status"))
	}

	// No non-user nodes remain -> clear guidance mentioning record.undo.
	if _, err := st.UndoOther(ctx, ""); err == nil || !strings.Contains(err.Error(), "record.undo") {
		t.Fatalf("UndoOther when only user remains: err = %v, want mention of record.undo", err)
	}
}

func TestUndoUserOnlyOptOutSettingRestoresUndoAnything(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Disable undo.user_only opt-out.
	if _, err := st.SetProperty(Automatic(ctx), domain.Ref{Kind: "setting", ID: domain.UndoUserOnlySetting}, "value", false); err != nil {
		t.Fatalf("disable undo.user_only: %v", err)
	}
	agentCtx := ByAgent(actionhistory.WithSurface(ctx, "mcp"))
	if _, err := st.Create(agentCtx, "task", "task-optout", map[string]any{"title": "Agent Task"}); err != nil {
		t.Fatalf("agent create: %v", err)
	}

	// Default Undo must now revert the agent mutation.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("Undo with undo.user_only=false: %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "task-optout"}); err == nil {
		t.Fatal("expected agent task reverted when undo.user_only=false")
	}
}

func TestUndoTreeRebuildPreservesOriginAndOriginDetail(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	userCtx := ByUser(actionhistory.WithSurface(ctx, "tui"))
	agentCtx, scope := callerpane.In(ByAgent(actionhistory.WithSurface(ctx, "cli")), "pane-rebuild-1")
	pipeCtx := domain.WithBackgroundOrigin(ctx, "Pipeline")

	if _, err := st.Create(userCtx, "task", "t-1", map[string]any{"title": "User"}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := st.Create(agentCtx, "task", "t-2", map[string]any{"title": "Agent"}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	scope.CloseAll()
	if _, err := st.Create(pipeCtx, "task", "t-3", map[string]any{"title": "Pipe"}); err != nil {
		t.Fatalf("create pipe: %v", err)
	}

	// Force full rebuild from events table via ensureUndoTreeTx.
	st.mu.Lock()
	db, err := st.openDBLocked()
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("openDB: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM undo_nodes; DELETE FROM undo_state;`); err != nil {
		st.mu.Unlock()
		t.Fatalf("clear undo tables: %v", err)
	}
	st.mu.Unlock()

	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree after rebuild: %v", err)
	}
	byRef := map[string]domain.UndoNode{}
	for _, n := range tree.Nodes {
		byRef[n.Ref.ID] = n
	}
	if got := byRef["t-1"]; got.Origin != domain.MutationOriginUser || got.OriginDetail != "tui" {
		t.Errorf("rebuilt t-1 = (%q, %q), want (user, tui)", got.Origin, got.OriginDetail)
	}
	if got := byRef["t-2"]; got.Origin != domain.MutationOriginAgent || got.OriginDetail != "pane-rebuild-1" {
		t.Errorf("rebuilt t-2 = (%q, %q), want (agent, pane-rebuild-1)", got.Origin, got.OriginDetail)
	}
	if got := byRef["t-3"]; got.Origin != domain.MutationOriginPipeline || got.OriginDetail != "Pipeline" {
		t.Errorf("rebuilt t-3 = (%q, %q), want (pipeline, Pipeline)", got.Origin, got.OriginDetail)
	}
}

func TestUntaggedBackgroundAndPipelineWritesNeverUndoAsUser(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if domain.IsUserMutationOrigin("") {
		t.Fatal("IsUserMutationOrigin(\"\") = true, want false")
	}

	userCtx := ByUser(actionhistory.WithSurface(ctx, "tui"))
	pipeCtx := domain.WithOrigin(ctx, "Pipeline")

	// User creates and edits a task.
	task, err := st.Create(userCtx, "task", "task-u-1", map[string]any{"title": "Original"})
	if err != nil {
		t.Fatalf("create user task: %v", err)
	}
	if _, err := st.SetProperty(userCtx, task.Ref(), "title", "User Edit"); err != nil {
		t.Fatalf("edit user task: %v", err)
	}

	// Bare untagged background context creates and patches a run record (reproducing the live bright.db bug).
	bareRun, err := st.Create(ctx, "run", "run-bare-1", map[string]any{"title": "Bare Run", "status": "running"})
	if err != nil {
		t.Fatalf("create bare run: %v", err)
	}
	if _, err := st.Patch(ctx, bareRun.Ref(), map[string]any{"artifacts": []string{"/tmp/bare.md"}}); err != nil {
		t.Fatalf("patch bare run: %v", err)
	}

	// Explicit Pipeline-origin context creates and patches a run record.
	pipeRun, err := st.Create(pipeCtx, "run", "run-pipe-1", map[string]any{"title": "Pipe Run", "status": "running"})
	if err != nil {
		t.Fatalf("create pipe run: %v", err)
	}
	if _, err := st.Patch(pipeCtx, pipeRun.Ref(), map[string]any{"artifacts": []string{"/tmp/pipe.md"}, "status": "passed"}); err != nil {
		t.Fatalf("patch pipe run: %v", err)
	}

	// Verify origins persisted in the undo tree.
	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree: %v", err)
	}
	for _, n := range tree.Nodes {
		switch n.Ref.ID {
		case "run-bare-1":
			if n.Origin != domain.MutationOriginSystem || n.IsUserTriggered() {
				t.Fatalf("run-bare-1 node = (%q, isUser=%v), want (system, false)", n.Origin, n.IsUserTriggered())
			}
		case "run-pipe-1":
			if n.Origin != domain.MutationOriginPipeline || n.IsUserTriggered() {
				t.Fatalf("run-pipe-1 node = (%q, isUser=%v), want (pipeline, false)", n.Origin, n.IsUserTriggered())
			}
		}
	}

	artifactCount := func(rec domain.Record) int {
		switch v := rec.Props["artifacts"].(type) {
		case []any:
			return len(v)
		case []string:
			return len(v)
		default:
			return 0
		}
	}

	// Default Undo #1 reverts the user edit ONLY; both bare and pipeline runs stay 100% intact.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("Undo #1: %v", err)
	}
	gotTask, err := st.Get(ctx, task.Ref())
	if err != nil || gotTask.Title() != "Original" {
		t.Fatalf("after Undo #1 task = %q (%v), want Original", gotTask.Title(), err)
	}
	if gotBare, err := st.Get(ctx, bareRun.Ref()); err != nil || artifactCount(gotBare) != 1 {
		t.Fatalf("bare run disturbed after user Undo #1: %+v err=%v", gotBare.Props, err)
	}
	if gotPipe, err := st.Get(ctx, pipeRun.Ref()); err != nil || gotPipe.StringProp("status") != "passed" || artifactCount(gotPipe) != 1 {
		t.Fatalf("pipeline run disturbed after user Undo #1: %+v err=%v", gotPipe.Props, err)
	}

	// Default Undo #2 reverts user task creation ONLY; runs remain untouched.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("Undo #2: %v", err)
	}
	if _, err := st.Get(ctx, task.Ref()); err == nil {
		t.Fatal("expected user task removed after Undo #2")
	}
	if _, err := st.Get(ctx, bareRun.Ref()); err != nil {
		t.Fatalf("bare run removed by user Undo #2: %v", err)
	}
	if _, err := st.Get(ctx, pipeRun.Ref()); err != nil {
		t.Fatalf("pipeline run removed by user Undo #2: %v", err)
	}

	// Default Undo #3 refuses to touch the remaining non-user run records.
	if _, err := st.Undo(ctx); err == nil || !strings.Contains(err.Error(), "record.undo_other") {
		t.Fatalf("Undo #3 err = %v, want guidance mentioning record.undo_other", err)
	}

	// UndoOther DOES revert the pipeline patch (artifacts cleared; run.status is latest-only).
	if _, err := st.UndoOther(ctx, ""); err != nil {
		t.Fatalf("UndoOther #1: %v", err)
	}
	if gotPipe, err := st.Get(ctx, pipeRun.Ref()); err != nil || artifactCount(gotPipe) != 0 {
		t.Fatalf("after UndoOther #1 pipeRun artifacts = %v (%v), want empty", gotPipe.Props["artifacts"], err)
	}
	// UndoOther #2 removes pipeRun creation; UndoOther #3 reverts bareRun artifacts patch.
	if _, err := st.UndoOther(ctx, ""); err != nil {
		t.Fatalf("UndoOther #2: %v", err)
	}
	if _, err := st.Get(ctx, pipeRun.Ref()); err == nil {
		t.Fatal("expected pipeRun removed after UndoOther #2")
	}
	if _, err := st.UndoOther(ctx, ""); err != nil {
		t.Fatalf("UndoOther #3: %v", err)
	}
	if gotBare, err := st.Get(ctx, bareRun.Ref()); err != nil || artifactCount(gotBare) != 0 {
		t.Fatalf("after UndoOther #3 bareRun artifacts = %v (%v), want empty", gotBare.Props["artifacts"], err)
	}
}
