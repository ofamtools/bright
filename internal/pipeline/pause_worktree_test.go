package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestPipelinePauseAndResumeBetweenSteps(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	task, _ := st.Create(ctx, "task", "task-pause-1", map[string]any{"title": "Pause test", "status": "todo"})
	_, err = st.Create(ctx, "pipeline", "pipe-pause", map[string]any{
		"title":       "Pauseable 3-Step Pipeline",
		"useWorktree": false,
		"steps": []map[string]any{
			{"id": "s1", "name": "Gate 1", "kind": "gate", "expect": "APPROVE", "prompt": "Approve step 1"},
			{"id": "s2", "name": "Step 2 Action", "kind": "record", "action": "test.step2"},
			{"id": "s3", "name": "Step 3 Done", "kind": "record", "action": "test.step3"},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	var step2Ran atomic.Int32
	var step3Ran atomic.Int32
	eng := NewEngine(st, nil, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		switch actionID {
		case "test.step2":
			step2Ran.Add(1)
		case "test.step3":
			step3Ran.Add(1)
		}
		return actionID + "-ok", nil
	})

	doneCh := make(chan domain.Record, 1)
	go func() {
		r, _ := eng.RunForTask(ctx, "pipe-pause", task.ID)
		doneCh <- r
	}()

	// Wait until step 1 blocks at the approval gate.
	var runID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "pipe-pause"}})
		if len(runs) > 0 && runs[0].StringProp("status") == "needs_input" {
			runID = runs[0].ID
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runID == "" {
		t.Fatalf("step 1 never reached needs_input")
	}

	// Pause the run, then advance step 1 — step 2 MUST stay pending while paused!
	if !eng.Pause(runID) {
		t.Fatalf("Pause(%s) returned false", runID)
	}
	if !eng.IsPaused(runID) {
		t.Fatalf("expected IsPaused(%s)=true", runID)
	}
	if !eng.Advance(runID, "ok") {
		t.Fatalf("Advance(%s) returned false", runID)
	}

	// Wait until run reflects paused before step 2.
	pausedBeforeStep2 := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, err := st.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err == nil {
			logs := ParseStepLogs(r)
			if r.StringProp("status") == "paused" && len(logs) == 3 && logs[0].Status == "passed" && logs[1].Status == "pending" {
				pausedBeforeStep2 = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !pausedBeforeStep2 {
		t.Fatalf("run did not pause cleanly between step 1 and step 2")
	}

	// Confirm step 2 does not execute while paused.
	time.Sleep(150 * time.Millisecond)
	if step2Ran.Load() != 0 {
		t.Fatalf("step 2 ran while pipeline was paused!")
	}

	// Resume — steps 2 and 3 must run and finish cleanly.
	if !eng.Resume(runID) {
		t.Fatalf("Resume(%s) returned false", runID)
	}
	select {
	case finalRun := <-doneCh:
		if finalRun.StringProp("status") != "passed" {
			t.Fatalf("expected passed after resume, got %q (%s)", finalRun.StringProp("status"), finalRun.StringProp("summary"))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for resumed pipeline to complete")
	}
	if step2Ran.Load() != 1 || step3Ran.Load() != 1 {
		t.Fatalf("expected step2=1 step3=1, got %d %d", step2Ran.Load(), step3Ran.Load())
	}
}

func TestPipelineCancelWhilePaused(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	_, _ = st.Create(ctx, "pipeline", "pipe-pause-cancel", map[string]any{
		"title":       "Cancel While Paused",
		"useWorktree": false,
		"steps": []map[string]any{
			{"id": "s1", "name": "Gate 1", "kind": "gate", "expect": "APPROVE"},
			{"id": "s2", "name": "Never Runs", "kind": "record", "action": "test.never"},
		},
	})
	var step2Ran atomic.Int32
	eng := NewEngine(st, nil, func(_ context.Context, _ string, _ map[string]any) (any, error) {
		step2Ran.Add(1)
		return nil, nil
	})

	doneCh := make(chan domain.Record, 1)
	go func() {
		r, _ := eng.Run(ctx, "pipe-pause-cancel")
		doneCh <- r
	}()

	var runID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "pipe-pause-cancel"}})
		if len(runs) > 0 && runs[0].StringProp("status") == "needs_input" {
			runID = runs[0].ID
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runID == "" {
		t.Fatalf("step 1 never entered needs_input")
	}
	eng.Pause(runID)
	eng.Advance(runID, "done")

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, err := st.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err == nil && r.StringProp("status") == "paused" && strings.Contains(r.StringProp("summary"), "Paused before") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !eng.Cancel(runID) {
		t.Fatalf("Cancel(%s) returned false", runID)
	}
	select {
	case finalRun := <-doneCh:
		if finalRun.StringProp("status") != "cancelled" {
			t.Fatalf("expected cancelled run, got %q", finalRun.StringProp("status"))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for paused run to cancel")
	}
	if step2Ran.Load() != 0 {
		t.Fatalf("step 2 must not execute when cancelled while paused")
	}
}

func TestInspectGitDirAndIsGitWorktree(t *testing.T) {
	base := t.TempDir()

	// 1. Plain directory (not in a git repo)
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if info := InspectGitDir(plain); info.InRepo || info.IsWorktree {
		t.Fatalf("plain dir should not be in repo: %+v", info)
	}

	// 2. Primary git checkout (.git directory)
	mainRepo := filepath.Join(base, "myrepo")
	if err := os.MkdirAll(filepath.Join(mainRepo, ".git", "worktrees", "wt-feat"), 0o755); err != nil {
		t.Fatal(err)
	}
	info := InspectGitDir(mainRepo)
	if !info.InRepo || info.IsWorktree || info.RepoRoot != mainRepo {
		t.Fatalf("primary repo mismatch: %+v", info)
	}
	if IsGitWorktree(mainRepo) {
		t.Fatalf("primary repo must not report IsGitWorktree=true")
	}

	// 3. Linked git worktree (.git file pointing into .git/worktrees/...)
	wtDir := filepath.Join(base, "myrepo-wt")
	nested := filepath.Join(wtDir, "sub", "pkg")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	gitdirTarget := filepath.Join(mainRepo, ".git", "worktrees", "wt-feat")
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitdirTarget+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtInfo := InspectGitDir(nested)
	if !wtInfo.InRepo || !wtInfo.IsWorktree || wtInfo.RepoRoot != wtDir || wtInfo.CommonDir != mainRepo {
		t.Fatalf("linked worktree mismatch: %+v", wtInfo)
	}
	if !IsGitWorktree(nested) {
		t.Fatalf("nested path inside linked worktree must report IsGitWorktree=true")
	}
}

func TestShouldAutoWorktreeRespectsSettingAndOverrides(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	pipeDefault := domain.Record{Kind: "pipeline", ID: "p1", Props: map[string]any{}}
	if !ShouldAutoWorktree(ctx, st, pipeDefault, nil) {
		t.Fatalf("expected default pipeline.auto_worktree=true")
	}

	pipeOptOut := domain.Record{Kind: "pipeline", ID: "p2", Props: map[string]any{"useWorktree": false}}
	if ShouldAutoWorktree(ctx, st, pipeOptOut, nil) {
		t.Fatalf("expected pipeline useWorktree=false to opt out")
	}

	// Flip global setting to false
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "pipeline.auto_worktree"}, "value", false)
	if ShouldAutoWorktree(ctx, st, pipeDefault, nil) {
		t.Fatalf("expected setting pipeline.auto_worktree=false to disable auto worktree")
	}

	// Explicit pipeline useWorktree=true overrides global setting=false
	pipeOptIn := domain.Record{Kind: "pipeline", ID: "p3", Props: map[string]any{"useWorktree": true}}
	if !ShouldAutoWorktree(ctx, st, pipeOptIn, nil) {
		t.Fatalf("expected pipeline useWorktree=true to override setting=false")
	}

	// Explicit run useWorktree=false overrides pipeline useWorktree=true
	if ShouldAutoWorktree(ctx, st, pipeOptIn, map[string]any{"useWorktree": false}) {
		t.Fatalf("expected run useWorktree=false to override pipeline useWorktree=true")
	}
}

func TestPipelineAutoWorktreeCreatesAndRecordsIsolatedWorktree(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	repoDir := filepath.Join(base, "demo-repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	task, _ := st.Create(ctx, "task", "task-wt-1", map[string]any{
		"title": "Isolate pipeline run",
		"cwd":   repoDir,
	})
	_, _ = st.Create(ctx, "pipeline", "pipe-wt", map[string]any{
		"title": "Worktree Pipe",
		"steps": []map[string]any{
			{"id": "s1", "name": "Print CWD", "kind": "shell", "command": "pwd"},
		},
	})

	var calls int
	var gotRepo, gotWT, gotBranch string
	eng := NewEngine(st, nil, nil)
	eng.SetWorktreeCreator(func(_ context.Context, repoRoot, wtPath, branch string) error {
		calls++
		gotRepo, gotWT, gotBranch = repoRoot, wtPath, branch
		return os.MkdirAll(wtPath, 0o755)
	})

	runRec, err := eng.RunForTask(ctx, "pipe-wt", task.ID)
	if err != nil {
		t.Fatalf("RunForTask: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected worktree creator called once, got %d", calls)
	}
	if gotRepo != repoDir {
		t.Fatalf("creator repoRoot = %q, want %q", gotRepo, repoDir)
	}
	if !strings.HasPrefix(gotBranch, "ofam.dev/mabuchii/isolate-pipeline-run-") {
		t.Fatalf("unexpected branch name %q", gotBranch)
	}
	if runRec.StringProp("worktreePath") != gotWT || runRec.StringProp("branch") != gotBranch || runRec.StringProp("worktreeId") == "" {
		t.Fatalf("run record missing worktree fields: %+v", runRec.Props)
	}
	wtRec, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: runRec.StringProp("worktreeId")})
	if err != nil {
		t.Fatalf("expected worktree record stored: %v", err)
	}
	if wtRec.StringProp("path") != gotWT || wtRec.StringProp("branch") != gotBranch {
		t.Fatalf("worktree record mismatch: %+v", wtRec.Props)
	}
	// Verify shell step actually ran inside the isolated worktree directory!
	logs := ParseStepLogs(runRec)
	if len(logs) != 1 {
		t.Fatalf("expected 1 step log, got %d", len(logs))
	}
	wantReal, _ := filepath.EvalSymlinks(gotWT)
	gotReal, _ := filepath.EvalSymlinks(strings.TrimSpace(logs[0].Output))
	if wantReal != gotReal {
		t.Fatalf("shell step cwd = %q, want isolated worktree %q", gotReal, wantReal)
	}
}

func TestPipelineAutoWorktreeSkipsWhenAlreadyInWorktreeOrOptedOut(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	mainRepo := filepath.Join(base, "repo")
	wtDir := filepath.Join(base, "repo-wt")
	if err := os.MkdirAll(filepath.Join(mainRepo, ".git", "worktrees", "existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+filepath.Join(mainRepo, ".git", "worktrees", "existing")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls int
	eng := NewEngine(st, nil, nil)
	eng.SetWorktreeCreator(func(_ context.Context, _, wtPath, _ string) error {
		calls++
		return os.MkdirAll(wtPath, 0o755)
	})

	// Case 1: Already inside an isolated git worktree -> must NOT create a nested worktree.
	_, _ = st.Create(ctx, "pipeline", "pipe-already-wt", map[string]any{
		"title": "Already WT",
		"cwd":   wtDir,
		"steps": []map[string]any{{"id": "s1", "name": "Echo", "kind": "shell", "command": "echo ok"}},
	})
	if _, err := eng.Run(ctx, "pipe-already-wt"); err != nil {
		t.Fatalf("run in existing worktree: %v", err)
	}
	if calls != 0 {
		t.Fatalf("expected 0 creator calls when already in a git worktree, got %d", calls)
	}

	// Case 2: Primary repo, but pipeline explicitly opts out with useWorktree=false.
	_, _ = st.Create(ctx, "pipeline", "pipe-opt-out", map[string]any{
		"title":       "No WT",
		"cwd":         mainRepo,
		"useWorktree": false,
		"steps":       []map[string]any{{"id": "s1", "name": "Echo", "kind": "shell", "command": "echo ok"}},
	})
	if _, err := eng.Run(ctx, "pipe-opt-out"); err != nil {
		t.Fatalf("run opted out: %v", err)
	}
	if calls != 0 {
		t.Fatalf("expected 0 creator calls when useWorktree=false, got %d", calls)
	}
}
