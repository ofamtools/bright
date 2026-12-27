package gitkit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BackupRefPrefix is where RemoveWorktree saves a safety reference before removing a worktree.
const BackupRefPrefix = "refs/bright/kept/"

// CommitInfo is one commit entry returned by Kit.Log.
type CommitInfo struct {
	Hash, Short, Author, Subject string
	Date                         int64
}

// MergePreview reports the in-memory result of git merge-tree without touching the worktree.
type MergePreview struct {
	Clean     bool
	Tree      string
	Conflicts []string
}

// Kit is the 9-method git facade over one directory, backed by a canonical Runner.
type Kit struct {
	dir    string
	runner *Runner
}

// NewKit constructs a Kit bound to dir using runner (or NewRunner() when nil).
func NewKit(dir string, runner *Runner) *Kit {
	return &Kit{dir: dir, runner: cmp.Or(runner, NewRunner())}
}

func (k *Kit) exec(ctx context.Context, timeout time.Duration, args ...string) (Result, error) {
	return k.runner.Exec(ctx, Call{Dir: k.dir, Args: args, Timeout: timeout})
}

// Status reads worktree branch, upstream, and change counts via porcelain v2 -z.
func (k *Kit) Status(ctx context.Context) (TreeStatus, error) {
	res, err := k.exec(ctx, ReadTimeout, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return TreeStatus{}, err
	}
	st, _, err := ParseStatusV2Z(res.Stdout)
	return st, err
}

// Files lists uncommitted and untracked paths via porcelain -z.
func (k *Kit) Files(ctx context.Context) ([]StatusEntry, error) {
	return k.runner.StatusZ(ctx, k.dir, "--no-renames", "--untracked-files=all")
}

// Diff returns unified diff text with color, ext-diff, and textconv disabled.
func (k *Kit) Diff(ctx context.Context, args ...string) (string, error) {
	res, err := k.exec(ctx, ReadTimeout, append([]string{"diff", "--no-color", "--no-ext-diff", "--no-textconv"}, args...)...)
	return string(res.Stdout), err
}

// Log returns up to limit commits reachable from rev (or HEAD when empty).
func (k *Kit) Log(ctx context.Context, limit int, rev string) ([]CommitInfo, error) {
	args := []string{"log", "-z", "--format=%H%x1f%h%x1f%an%x1f%ct%x1f%s"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	if rev != "" {
		args = append(args, rev)
	}
	res, err := k.exec(ctx, ReadTimeout, args...)
	if err != nil {
		return nil, err
	}
	var out []CommitInfo
	for _, rec := range SplitNUL(res.Stdout) {
		if f := strings.Split(rec, "\x1f"); len(f) >= 5 {
			ts, _ := strconv.ParseInt(f[3], 10, 64)
			out = append(out, CommitInfo{Hash: f[0], Short: f[1], Author: f[2], Date: ts, Subject: f[4]})
		}
	}
	return out, nil
}

// Commit creates a commit with message and optional extra flags.
func (k *Kit) Commit(ctx context.Context, message string, args ...string) (string, error) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return "", errors.New("commit message is required")
	}
	res, err := k.exec(ctx, WriteTimeout, append([]string{"commit", "-m", msg}, args...)...)
	return strings.TrimSpace(string(res.Stdout)), err
}

// AddWorktree creates a worktree at path on branch (creating branch from base if absent).
func (k *Kit) AddWorktree(ctx context.Context, path, branch, base string) (bool, error) {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false, fmt.Errorf("invalid branch name %q", branch)
	}
	if _, err := k.exec(ctx, ReadTimeout, "check-ref-format", "--branch", branch); err != nil {
		return false, fmt.Errorf("invalid branch name %q: %w", branch, err)
	}
	_, refErr := k.exec(ctx, ReadTimeout, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if ge := (*Error)(nil); refErr != nil && (!errors.As(refErr, &ge) || ge.ExitCode != 1) {
		return false, refErr
	}
	exists := refErr == nil
	if exists && base != "" {
		return false, fmt.Errorf("branch %s already exists", branch)
	}
	args := []string{"worktree", "add", "--", path, branch}
	if !exists {
		args = []string{"worktree", "add", "-b", branch, "--", path}
		if base != "" {
			args = append(args, base)
		}
	}
	_, err := k.exec(ctx, WriteTimeout, args...)
	return !exists, err
}

// RemoveWorktree saves a backup reference for the worktree's HEAD commit before removing path.
func (k *Kit) RemoveWorktree(ctx context.Context, path string, force bool) (string, error) {
	var backupRef string
	if res, err := k.runner.Exec(ctx, Call{Dir: path, Args: []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"}, Timeout: ReadTimeout}); err == nil {
		if sha := strings.TrimSpace(string(res.Stdout)); sha != "" {
			ref := BackupRefPrefix + sanitizeRefPart(filepath.Base(path)) + "-" + time.Now().UTC().Format("20060102-150405.000") + "/head"
			if _, err := k.exec(ctx, ReadTimeout, "update-ref", ref, sha); err != nil {
				return "", err
			}
			backupRef = ref
		}
	}
	args := []string{"worktree", "remove", "--", path}
	if force {
		args = []string{"worktree", "remove", "--force", "--", path}
	}
	_, err := k.exec(ctx, WriteTimeout, args...)
	return backupRef, err
}

// PreviewMerge computes an in-memory merge of ours and theirs via git merge-tree.
func (k *Kit) PreviewMerge(ctx context.Context, ours, theirs string) (MergePreview, error) {
	res, err := k.exec(ctx, ReadTimeout, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	clean, raw := err == nil, res.Stdout
	if ge := (*Error)(nil); err != nil && (!errors.As(err, &ge) || ge.ExitCode != 1) {
		return MergePreview{}, err
	} else if ge != nil {
		raw = ge.Stdout
	}
	p := SplitNUL(raw)
	if len(p) == 0 {
		return MergePreview{Clean: clean}, nil
	}
	out := MergePreview{Clean: clean, Tree: strings.TrimSpace(p[0])}
	if !clean {
		out.Conflicts = p[1:]
	}
	return out, nil
}

// Merge merges ref into the current worktree.
func (k *Kit) Merge(ctx context.Context, ref string, args ...string) (string, error) {
	res, err := k.exec(ctx, WriteTimeout, append(append([]string{"merge"}, args...), ref)...)
	return strings.TrimSpace(string(res.Stdout)), err
}

func sanitizeRefPart(s string) string {
	return cmp.Or(strings.Trim(strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s), "-"), "worktree")
}
