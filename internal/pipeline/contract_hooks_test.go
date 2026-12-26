package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/store"
)

func TestComputeAndVerifyContractSHA(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "contract_a.go")
	bPath := filepath.Join(dir, "sub", "contract_b.json")
	if err := os.MkdirAll(filepath.Dir(bPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(aPath, []byte("package contract\nconst V = 1\n"), 0o644); err != nil {
		t.Fatalf("write a: %v", err)
	}
	if err := os.WriteFile(bPath, []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatalf("write b: %v", err)
	}

	sha1, err := ComputeContractSHA(dir, []string{"sub/contract_b.json", "contract_a.go"})
	if err != nil {
		t.Fatalf("ComputeContractSHA 1: %v", err)
	}
	sha2, err := ComputeContractSHA(dir, []string{"contract_a.go", "sub/contract_b.json", "contract_a.go"})
	if err != nil {
		t.Fatalf("ComputeContractSHA 2: %v", err)
	}
	if sha1 == "" || sha1 != sha2 {
		t.Fatalf("expected deterministic order-independent SHA, got %q vs %q", sha1, sha2)
	}
	if err := VerifyContractSHA(dir, sha1, []string{"contract_a.go", "sub/contract_b.json"}); err != nil {
		t.Fatalf("VerifyContractSHA should pass on unchanged files: %v", err)
	}

	// Mutate a locked file -> VerifyContractSHA fails fast with clear mismatch message!
	if err := os.WriteFile(aPath, []byte("package contract\nconst V = 2\n"), 0o644); err != nil {
		t.Fatalf("mutate a: %v", err)
	}
	err = VerifyContractSHA(dir, sha1, []string{"contract_a.go", "sub/contract_b.json"})
	if err == nil {
		t.Fatal("expected VerifyContractSHA error after locked file mutation")
	}
	if !strings.Contains(err.Error(), "contract SHA mismatch") || !strings.Contains(err.Error(), "contract_a.go") {
		t.Fatalf("expected clear mismatch error mentioning contract_a.go, got: %v", err)
	}
}

func TestEngineContractSHAFailsFastOnMutation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	dir := t.TempDir()
	locked := filepath.Join(dir, "locked_test.go")
	if err := os.WriteFile(locked, []byte("package p\n// locked\n"), 0o644); err != nil {
		t.Fatalf("write locked: %v", err)
	}
	expectedSHA, err := ComputeContractSHA(dir, []string{"locked_test.go"})
	if err != nil {
		t.Fatalf("compute sha: %v", err)
	}

	_, err = st.Create(ctx, "pipeline", "pipe-contract", map[string]any{
		"title":       "Contract Guarded Pipeline",
		"cwd":         dir,
		"useWorktree": false,
		"lockedFiles": []string{"locked_test.go"},
		"contractSHA": expectedSHA,
		"steps": []map[string]any{
			{"id": "s1", "name": "Tamper Step", "kind": "record", "action": "test.tamper"},
			{"id": "s2", "name": "Never Runs", "kind": "record", "action": "test.after"},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	step2Ran := false
	eng := NewEngine(st, nil, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		switch actionID {
		case "test.tamper":
			if werr := os.WriteFile(locked, []byte("package p\n// TAMPERED\n"), 0o644); werr != nil {
				return nil, werr
			}
			return "tampered", nil
		case "test.after":
			step2Ran = true
			return "ran", nil
		}
		return nil, nil
	})

	runRec, err := eng.Run(ctx, "pipe-contract")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if runRec.StringProp("status") != "failed" {
		t.Fatalf("expected failed run on contract tamper, got %q (%s)", runRec.StringProp("status"), runRec.StringProp("summary"))
	}
	if !strings.Contains(runRec.StringProp("summary"), "contract SHA mismatch") {
		t.Fatalf("expected contract SHA mismatch in summary, got %q", runRec.StringProp("summary"))
	}
	if step2Ran {
		t.Fatal("step 2 must not execute after step 1 violated locked contractSHA")
	}
}

func TestEngineLoopBackToRetryAndHardCap(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Case 1: Step 2 fails twice then succeeds on 3rd attempt (default maxRetries=2 -> 1 initial + 2 retries).
	_, err = st.Create(ctx, "pipeline", "pipe-loop-ok", map[string]any{
		"title":       "Loopback Success",
		"useWorktree": false,
		"steps": []map[string]any{
			{"id": "s-fix", "name": "Implement Fix", "kind": "record", "action": "test.fix"},
			{"id": "s-verify", "name": "Verify Gate", "kind": "record", "action": "test.verify", "loopBackTo": "s-fix"},
			{"id": "s-done", "name": "Finish", "kind": "record", "action": "test.finish"},
		},
	})
	if err != nil {
		t.Fatalf("create pipe-loop-ok: %v", err)
	}

	fixCalls, verifyCalls, finishCalls := 0, 0, 0
	eng := NewEngine(st, nil, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		switch actionID {
		case "test.fix":
			fixCalls++
			return fmt.Sprintf("fix-%d", fixCalls), nil
		case "test.verify":
			verifyCalls++
			if verifyCalls < 3 {
				return "", fmt.Errorf("lint failed on try %d", verifyCalls)
			}
			return "verified", nil
		case "test.finish":
			finishCalls++
			return "done", nil
		}
		return nil, nil
	})

	runRec, err := eng.Run(ctx, "pipe-loop-ok")
	if err != nil {
		t.Fatalf("Run pipe-loop-ok: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed after loopback retries, got %q (%s)", runRec.StringProp("status"), runRec.StringProp("summary"))
	}
	if fixCalls != 3 || verifyCalls != 3 || finishCalls != 1 {
		t.Fatalf("call counts = fix:%d verify:%d finish:%d, want 3/3/1", fixCalls, verifyCalls, finishCalls)
	}
	logs := ParseStepLogs(runRec)
	if len(logs) != 3 || logs[0].Attempts != 3 || logs[1].Attempts != 3 || len(logs[1].AttemptLog) < 3 {
		t.Fatalf("expected attempt history recorded in step logs, got %+v", logs)
	}

	// Case 2: maxRetries=99 is hard-capped at 5 (so total executions = 1 initial + 5 retries = 6).
	if got := EffectiveLoopBackMaxRetries(0); got != DefaultLoopBackMaxRetries {
		t.Fatalf("default maxRetries = %d, want %d", got, DefaultLoopBackMaxRetries)
	}
	if got := EffectiveLoopBackMaxRetries(99); got != HardCapLoopBackMaxRetries {
		t.Fatalf("capped maxRetries = %d, want %d", got, HardCapLoopBackMaxRetries)
	}

	_, err = st.Create(ctx, "pipeline", "pipe-loop-cap", map[string]any{
		"title":       "Loopback Hard Cap",
		"useWorktree": false,
		"steps": []map[string]any{
			{"id": "s1", "name": "Build", "kind": "record", "action": "cap.build"},
			{"id": "s2", "name": "Check", "kind": "record", "action": "cap.check", "loopBackTo": "Build", "maxRetries": 99},
		},
	})
	if err != nil {
		t.Fatalf("create pipe-loop-cap: %v", err)
	}

	buildCalls, checkCalls := 0, 0
	engCap := NewEngine(st, nil, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		switch actionID {
		case "cap.build":
			buildCalls++
			return "ok", nil
		case "cap.check":
			checkCalls++
			return "", fmt.Errorf("always fails")
		}
		return nil, nil
	})
	capRun, err := engCap.Run(ctx, "pipe-loop-cap")
	if err != nil {
		t.Fatalf("Run pipe-loop-cap: %v", err)
	}
	if capRun.StringProp("status") != "failed" {
		t.Fatalf("expected failed run when retries exhausted, got %q", capRun.StringProp("status"))
	}
	if buildCalls != 6 || checkCalls != 6 {
		t.Fatalf("expected hard cap of 5 retries (6 total attempts), got build=%d check=%d", buildCalls, checkCalls)
	}
}

func TestRequireCleanTreeAndCommitAfterStepHooks(t *testing.T) {
	ctx := context.Background()

	// BRIGHT_NO_EXEC=1 skips shell-out cleanly when no custom runner is injected.
	t.Setenv("BRIGHT_NO_EXEC", "1")
	if err := CheckCleanTree(ctx, t.TempDir(), nil); err != nil {
		t.Fatalf("CheckCleanTree under BRIGHT_NO_EXEC=1 should skip cleanly, got %v", err)
	}
	step, err := BeginStepCommit(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	committed, _, err := step.Commit(ctx, "checkpoint")
	if err != nil || committed {
		t.Fatalf("StepCommit under BRIGHT_NO_EXEC=1 should skip cleanly, got committed=%v err=%v", committed, err)
	}

	// Injectable runner: dirty tree blocks requireCleanTree.
	dirtyRunner := func(_ context.Context, _ string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "status" && args[1] == "--porcelain" {
			return " M dirty.go", nil
		}
		return "", nil
	}
	if err := CheckCleanTree(ctx, t.TempDir(), dirtyRunner); err == nil || !strings.Contains(err.Error(), "working tree is not clean") {
		t.Fatalf("expected dirty tree error, got %v", err)
	}

	// End-to-end Engine test with injectable git runner:
	// Step 1 requires clean tree (passes), produces changes, commitAfterStep commits checkpoint!
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	dir := t.TempDir()
	_, err = st.Create(ctx, "pipeline", "pipe-git-hooks", map[string]any{
		"title":       "Git Hooks Pipeline",
		"cwd":         dir,
		"useWorktree": false,
		"steps": []map[string]any{
			{
				"id":               "step-impl",
				"name":             "Implement Feature",
				"kind":             "record",
				"action":           "test.work",
				"requireCleanTree": true,
				"commitAfterStep":  true,
			},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	dirty := false
	var gitCalls []string
	eng := NewEngine(st, nil, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		if actionID == "test.work" {
			dirty = true
			return "implemented", nil
		}
		return nil, nil
	})
	eng.SetGitRunner(func(_ context.Context, _ string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		gitCalls = append(gitCalls, joined)
		if len(args) >= 1 && args[0] == "status" {
			if dirty {
				return " M feature.go", nil
			}
			return "", nil
		}
		if len(args) >= 1 && args[0] == "commit" {
			dirty = false
		}
		return "ok", nil
	})

	runRec, err := eng.Run(ctx, "pipe-git-hooks")
	if err != nil {
		t.Fatalf("Run pipe-git-hooks: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed run, got %q (%s)", runRec.StringProp("status"), runRec.StringProp("summary"))
	}
	wantCommitMsg := fmt.Sprintf("checkpoint(%s/step-impl): Implement Feature", runRec.ID)
	sawCommit := false
	for _, call := range gitCalls {
		if strings.HasPrefix(call, "commit --only -m "+wantCommitMsg+" ") {
			sawCommit = true
		}
		if strings.Contains(call, "add -A") || strings.Contains(call, "--no-verify") {
			t.Errorf("git %s", call)
		}
	}
	if !sawCommit {
		t.Fatalf("expected structured checkpoint commit %q, got calls: %v", wantCommitMsg, gitCalls)
	}

	// Now verify Engine fails fast when requireCleanTree sees a dirty tree!
	dirty = true
	failRun, err := eng.Run(ctx, "pipe-git-hooks")
	if err != nil {
		t.Fatalf("Run dirty: %v", err)
	}
	if failRun.StringProp("status") != "failed" || !strings.Contains(failRun.StringProp("summary"), "working tree is not clean") {
		t.Fatalf("expected failed run on dirty tree, got status=%q summary=%q", failRun.StringProp("status"), failRun.StringProp("summary"))
	}
}
