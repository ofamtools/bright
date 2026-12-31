package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gitwork"
	"ofam.dev/mabuchii/internal/store"
)

// GitDirInfo describes the git checkout status of a directory without shelling out.
type GitDirInfo struct {
	InRepo     bool
	IsWorktree bool
	RepoRoot   string // directory containing .git
	GitDir     string // resolved .git directory (or linked worktree gitdir)
	CommonDir  string // primary repository root when IsWorktree is true
}

// WorktreeCreator creates an isolated git worktree at wtPath on branch from repoRoot.
type WorktreeCreator func(ctx context.Context, repoRoot, wtPath, branch string) error

// InspectGitDir walks upward from cwd to determine whether cwd is inside a git
// repository and whether it is already an isolated linked git worktree.
func InspectGitDir(cwd string) GitDirInfo {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return GitDirInfo{}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		dotGit := filepath.Join(dir, ".git")
		fi, err := os.Stat(dotGit)
		if err == nil {
			if fi.IsDir() {
				return GitDirInfo{
					InRepo:     true,
					IsWorktree: false,
					RepoRoot:   dir,
					GitDir:     dotGit,
					CommonDir:  dir,
				}
			}
			// A regular `.git` file containing `gitdir: ...` marks a linked git worktree (or submodule).
			raw, rerr := os.ReadFile(dotGit)
			if rerr == nil {
				gitDir := parseGitDirFile(dir, string(raw))
				isWT, commonRoot := classifyLinkedGitDir(gitDir)
				return GitDirInfo{
					InRepo:     true,
					IsWorktree: isWT,
					RepoRoot:   dir,
					GitDir:     gitDir,
					CommonDir:  commonRoot,
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return GitDirInfo{}
		}
		dir = parent
	}
}

// IsGitWorktree reports whether cwd is already inside an isolated linked git worktree.
func IsGitWorktree(cwd string) bool {
	return InspectGitDir(cwd).IsWorktree
}

func parseGitDirFile(repoRoot, content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "gitdir:") {
			target := strings.TrimSpace(line[len("gitdir:"):])
			if target == "" {
				return ""
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(repoRoot, target)
			}
			return filepath.Clean(target)
		}
	}
	return ""
}

func classifyLinkedGitDir(gitDir string) (isWorktree bool, commonRoot string) {
	if gitDir == "" {
		return false, ""
	}
	cleaned := filepath.ToSlash(filepath.Clean(gitDir))
	const marker = "/.git/worktrees/"
	if idx := strings.Index(cleaned, marker); idx >= 0 {
		return true, filepath.FromSlash(cleaned[:idx])
	}
	// Worktrees created from bare repos use `<repo>/worktrees/<name>` with a commondir file.
	if raw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		rel := strings.TrimSpace(string(raw))
		if rel != "" {
			common := rel
			if !filepath.IsAbs(common) {
				common = filepath.Clean(filepath.Join(gitDir, common))
			}
			if filepath.Base(common) == ".git" {
				common = filepath.Dir(common)
			}
			return true, common
		}
	}
	return false, ""
}

// ShouldAutoWorktree resolves whether a pipeline run should automatically isolate
// into a git worktree, honoring explicit run/pipeline `useWorktree` overrides first,
// then falling back to `setting:pipeline.auto_worktree` (default true).
func ShouldAutoWorktree(ctx context.Context, st *store.Store, pipeRec domain.Record, runProps map[string]any) bool {
	if v, ok := explicitBool(runProps, "useWorktree"); ok {
		return v
	}
	if v, ok := explicitBool(pipeRec.Props, "useWorktree"); ok {
		return v
	}
	if st == nil {
		return true
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "pipeline.auto_worktree"})
	if err != nil {
		return true
	}
	if v, ok := explicitBool(rec.Props, "value"); ok {
		return v
	}
	return true
}

func explicitBool(props map[string]any, key string) (bool, bool) {
	if props == nil {
		return false, false
	}
	raw, ok := props[key]
	if !ok || raw == nil {
		return false, false
	}
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		switch s {
		case "true", "1", "yes", "on":
			return true, true
		case "false", "0", "no", "off":
			return false, true
		}
	}
	return false, false
}

// AutoWorktreeBranch builds a clean, deterministic git branch name for an isolated pipeline run.
func AutoWorktreeBranch(runID, taskID, taskTitle string) string {
	base := slugify(taskTitle)
	if base == "" {
		base = slugify(taskID)
	}
	if base == "" {
		base = "pipeline-run"
	}
	if len(base) > 36 {
		base = strings.TrimRight(base[:36], "-")
	}
	suffix := slugify(runID)
	if len(suffix) > 10 {
		suffix = suffix[len(suffix)-10:]
	}
	if suffix == "" {
		return "ofam.dev/mabuchii/" + base
	}
	return fmt.Sprintf("ofam.dev/mabuchii/%s-%s", base, suffix)
}

// AutoWorktreePath computes an isolated directory outside the main git working tree.
func AutoWorktreePath(repoRoot, runID, branch string) string {
	parent := filepath.Dir(filepath.Clean(repoRoot))
	repoName := slugify(filepath.Base(repoRoot))
	if repoName == "" {
		repoName = "repo"
	}
	leaf := slugify(strings.TrimPrefix(branch, "ofam.dev/mabuchii/"))
	if leaf == "" {
		leaf = slugify(runID)
	}
	if leaf == "" {
		leaf = "run"
	}
	return filepath.Join(parent, ".mabuchii-worktrees", repoName+"-"+leaf)
}

// makeWorktree begins at the newest main branch of the remote, as far as that can be had. repo is
// what Mabuchii knows of the repo, and can be empty.
func makeWorktree(ctx context.Context, repo domain.Record, repoRoot, wtPath, branch string) (gitwork.Begin, error) {
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return gitwork.Begin{}, err
	}
	git := gitwork.In(repoRoot, domain.ResolveCwd(repo.StringProp("pushKey")))
	git.MainIs(repo.StringProp("defaultBranch"))
	return git.NewFolder(ctx, wtPath, branch)
}

// AutoWorktreeOutcome records the result of auto-worktree preparation for a pipeline run.
type AutoWorktreeOutcome struct {
	WorktreePath string
	WorktreeID   string
	RepoID       string
	Branch       string
	Created      bool
	Began        gitwork.Begin // empty when Mabuchii did not make the worktree itself
	AlreadyInWT  bool
}

func prepareAutoWorktree(ctx context.Context, st *store.Store, pipeRec, runRec domain.Record, taskID, taskTitle, rawCwd string, creator WorktreeCreator) AutoWorktreeOutcome {
	if existing := strings.TrimSpace(runRec.StringProp("worktreePath")); existing != "" {
		return AutoWorktreeOutcome{
			WorktreePath: existing,
			WorktreeID:   runRec.StringProp("worktreeId"),
			RepoID:       runRec.StringProp("repoId"),
			Branch:       runRec.StringProp("branch"),
			AlreadyInWT:  true,
		}
	}
	if !ShouldAutoWorktree(ctx, st, pipeRec, runRec.Props) {
		return AutoWorktreeOutcome{}
	}
	// Never mutate the ambient repo in unrelated in-memory unit tests when no cwd or custom creator was given.
	if strings.TrimSpace(rawCwd) == "" && creator == nil && (st == nil || st.Path() == "" || st.Path() == ":memory:") {
		return AutoWorktreeOutcome{}
	}
	resolvedCwd := domain.ResolveCwd(rawCwd)
	info := InspectGitDir(resolvedCwd)
	if !info.InRepo {
		return AutoWorktreeOutcome{}
	}
	if info.IsWorktree {
		return AutoWorktreeOutcome{
			WorktreePath: info.RepoRoot,
			AlreadyInWT:  true,
		}
	}
	repoID := "repo-" + shortHash(info.RepoRoot)
	var began gitwork.Begin
	if creator == nil {
		if domain.Env("NO_EXEC") == "1" {
			return AutoWorktreeOutcome{}
		}
		creator = func(ctx context.Context, repoRoot, wtPath, branch string) (err error) {
			var repo domain.Record
			if st != nil {
				repo, _ = st.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}) // a new one has no record yet
			}
			began, err = makeWorktree(ctx, repo, repoRoot, wtPath, branch)
			return err
		}
	}

	branch := AutoWorktreeBranch(runRec.ID, taskID, taskTitle)
	wtPath := AutoWorktreePath(info.RepoRoot, runRec.ID, branch)
	if err := creator(ctx, info.RepoRoot, wtPath, branch); err != nil {
		return AutoWorktreeOutcome{}
	}
	if abs, err := filepath.Abs(wtPath); err == nil {
		wtPath = abs
	}

	wtID := "wt-" + shortHash(wtPath)
	if st != nil {
		repoTitle := filepath.Base(info.RepoRoot)
		if _, err := st.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}); err != nil {
			// Git tracking finds the real default branch when it looks at the repo.
			_, _ = st.Upsert(ctx, "repo", repoID, map[string]any{
				"title": repoTitle, "path": info.RepoRoot, "defaultBranch": "main", "defaultBranchSetBy": store.SetByMabuchii, "status": "active",
			})
		}
		wtProps := map[string]any{
			"title":      fmt.Sprintf("%s (%s)", repoTitle, branch),
			"repoId":     repoID,
			"path":       wtPath,
			"branch":     branch,
			"baseBranch": cmp.Or(began.Main, "main"),
			"status":     "active",
			"autoDelete": true,
			"runId":      runRec.ID,
			"madeForRun": runRec.ID,
		}
		if began.Commit != "" {
			wtProps["baseCommit"] = began.Commit
		}
		if taskID != "" {
			wtProps["taskId"] = taskID
		}
		_, _ = st.Upsert(ctx, "worktree", wtID, wtProps)
		_, _ = st.Patch(ctx, runRec.Ref(), map[string]any{
			"useWorktree":  true,
			"repoId":       repoID,
			"worktreeId":   wtID,
			"worktreePath": wtPath,
			"branch":       branch,
		})
		_, _ = st.Relate(ctx, runRec.Ref(), "uses_worktree", domain.Ref{Kind: "worktree", ID: wtID}, nil)
	}
	return AutoWorktreeOutcome{
		WorktreePath: wtPath,
		WorktreeID:   wtID,
		RepoID:       repoID,
		Branch:       branch,
		Created:      true,
		Began:        began,
	}
}
