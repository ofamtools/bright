package dispatch_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestWorktreeRegisterArtifactsManifestPRCreateAndBabysit(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Create a real temp git repo + real git worktree to verify auto-detection + safe cleanup!
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo-repo")
	wtDir := filepath.Join(tmp, "demo-wt-feat")
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %s (%v)", args, dir, string(out), err)
		}
	}
	_ = os.MkdirAll(repoDir, 0o755)
	runGit(repoDir, "init", "-b", "main")
	runGit(repoDir, "config", "user.email", "test@mabuchii.local")
	runGit(repoDir, "config", "user.name", "Mabuchii Test")
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# demo\n"), 0o644)
	runGit(repoDir, "add", "README.md")
	runGit(repoDir, "commit", "-m", "init")
	runGit(repoDir, "worktree", "add", "-b", "feat/pr-flow", wtDir, "main")

	cat := catalog.NewDefault()
	pipeEng := pipeline.NewEngine(st, nil, nil)
	disp := dispatch.New(st, cat, nil, pipeEng)
	pipeEng.SetInvoker(func(c context.Context, action string, args map[string]any) (any, error) {
		return disp.Execute(c, action, args)
	})

	// Create a task and a pipeline with:
	// 1. record: worktree.register
	// 2. shell: verify cwd automatically switched to wtDir & MABUCHII_WORKTREE_PATH + MABUCHII_ARTIFACTS_DIR are set!
	// 3. record: pr.create (draft: true)
	// 4. record: pr.babysit (readyOnGreen: true, reviewers: "teammate")
	taskRec, _ := st.Create(ctx, "task", "task-wt-1", map[string]any{"title": "Ship PR Flow", "cwd": repoDir, "status": "todo"})
	specFile := filepath.Join(tmp, "spec-ship.md")
	_ = os.WriteFile(specFile, []byte("# Spec\n"), 0o644)

	pipeRec, _ := st.Create(ctx, "pipeline", "pipe-wt-pr", map[string]any{
		"title": "Worktree + PR Flow",
		"steps": []map[string]any{
			{
				"id": "w1-reg", "name": "Register Worktree", "kind": "record",
				"action": "worktree.register",
				"args":   map[string]any{"path": wtDir, "branch": "feat/pr-flow", "taskId": "{{taskId}}"},
			},
			{
				"id": "w2-art", "name": "Report Spec Artifact", "kind": "record",
				"action": "pipeline.report_artifact",
				"args":   map[string]any{"path": specFile, "title": "Ship Spec"},
			},
			{
				"id": "w3-shell", "name": "Verify Worktree Cwd & Env", "kind": "shell",
				"command": "pwd && echo WT=$MABUCHII_WORKTREE_PATH && echo DIR=$MABUCHII_ARTIFACTS_DIR",
			},
			{
				"id": "w4-pr", "name": "Create Draft PR", "kind": "record",
				"action": "pr.create",
				"args":   map[string]any{"title": "{{taskTitle}}", "draft": true, "taskId": "{{taskId}}"},
			},
			{
				"id": "w5-baby", "name": "Babysit PR CI", "kind": "record",
				"action": "pr.babysit",
				"args":   map[string]any{"readyOnGreen": true, "reviewers": "teammate"},
			},
		},
	})

	// Set cleanup delay to 0 in test so cleanup_scheduled doesn't race with explicit cleanup assertion below.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "pipeline.worktree_cleanup_delay_sec"}, "value", 0)

	runRec, err := pipeEng.RunForTask(ctx, pipeRec.ID, taskRec.ID)
	if err != nil {
		t.Fatalf("RunForTask: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected run passed, got %q (%s)", runRec.StringProp("status"), runRec.StringProp("summary"))
	}

	// Verify manifest.json and numbered stage outputs exist on disk!
	manifestPath := runRec.StringProp("manifestPath")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected manifest.json on disk at %q: %v", manifestPath, err)
	}

	// Verify shell stage ran inside wtDir!
	logs := pipeline.ParseStepLogs(runRec)
	if len(logs) < 3 || !strings.Contains(logs[2].Output, filepath.Base(wtDir)) {
		t.Fatalf("expected shell stage to run inside registered worktree %q, got output=%q", wtDir, logs[2].Output)
	}

	// Verify Repo & Worktree nouns created and connected to the artifact document!
	wtID := runRec.StringProp("worktreeId")
	repoID := runRec.StringProp("repoId")
	if wtID == "" || repoID == "" {
		t.Fatalf("expected run linked to worktreeId & repoId, got wt=%q repo=%q", wtID, repoID)
	}
	wtGraph, err := st.ConnectedGraph(ctx, domain.Ref{Kind: "worktree", ID: wtID}, 1)
	if err != nil {
		t.Fatalf("worktree ConnectedGraph: %v", err)
	}
	foundDoc, foundRepo := false, false
	for _, n := range wtGraph.Direct {
		if n.Record.Kind == "document" && strings.Contains(n.Record.Title(), "Ship Spec") {
			foundDoc = true
		}
		if n.Record.Kind == "repo" && n.Record.ID == repoID {
			foundRepo = true
		}
	}
	if !foundDoc || !foundRepo {
		t.Fatalf("expected worktree connected to repo & Ship Spec artifact (foundDoc=%v foundRepo=%v)", foundDoc, foundRepo)
	}

	// Verify Draft PR was created and promoted to open + passing + reviewers by pr.babysit!
	prID := runRec.StringProp("prId")
	prRec, err := st.Get(ctx, domain.Ref{Kind: "pr", ID: prID})
	if err != nil {
		t.Fatalf("expected linked PR record %q: %v", prID, err)
	}
	if prRec.BoolProp("draft") || prRec.StringProp("status") != "open" || prRec.StringProp("checks") != "passing" || prRec.StringProp("reviewers") != "teammate" {
		t.Fatalf("expected PR promoted ready+passing+reviewers, got %+v", prRec.Props)
	}

	// Verify safe worktree cleanup refuses dirty worktree, then succeeds cleanly once clean!
	_ = os.WriteFile(filepath.Join(wtDir, "dirty.txt"), []byte("uncommitted"), 0o644)
	if _, err := disp.Execute(ctx, "worktree.cleanup", map[string]any{"id": wtID}); err == nil {
		t.Fatalf("expected worktree.cleanup to refuse dirty worktree")
	}
	_ = os.Remove(filepath.Join(wtDir, "dirty.txt"))
	if _, err := disp.Execute(ctx, "worktree.cleanup", map[string]any{"id": wtID}); err != nil {
		t.Fatalf("expected worktree.cleanup to remove clean merged worktree: %v", err)
	}
	wtAfter, _ := st.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID})
	if wtAfter.StringProp("status") != "removed" {
		t.Fatalf("expected worktree status=removed, got %q", wtAfter.StringProp("status"))
	}
}
