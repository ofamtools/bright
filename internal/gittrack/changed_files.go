package gittrack

import (
	"context"
	"slices"
	"strings"
)

// ChangedFiles lists the files of a worktree that differ from the default branch: commits of its
// own, uncommitted changes and new files. Paths start at the top folder. When the work is merged
// already, only what is uncommitted counts.
func ChangedFiles(ctx context.Context, worktree, defaultBranch string, merged bool) ([]string, error) {
	g := newGitDir(worktree)
	base := "HEAD"
	if !merged && defaultBranch != "" {
		args := []string{"merge-base", "HEAD"}
		for _, name := range []string{"refs/heads/" + defaultBranch, "refs/remotes/origin/" + defaultBranch} {
			if g.ok(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}") {
				args = append(args, name)
			}
		}
		// With two names git takes the nearest point that either of them has.
		if len(args) > 2 {
			if out, err := g.run(ctx, args...); err == nil && out != "" {
				base = out
			}
		}
	}
	var files []string
	for _, args := range [][]string{
		{"diff", "--name-only", "--no-renames", "--ignore-submodules", "-z", base, "--"},
		{"ls-files", "--others", "--exclude-standard", "-z"},
	} {
		out, err := g.run(ctx, args...)
		if err != nil {
			if args[0] == "diff" && !g.ok(ctx, "rev-parse", "--verify", "--quiet", "HEAD") {
				continue // no commit yet
			}
			return nil, err
		}
		for name := range strings.SplitSeq(out, "\x00") {
			if name != "" {
				files = append(files, name)
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// CountUncommitted is how many files of a worktree are changed or new and not committed.
func CountUncommitted(ctx context.Context, worktree string) (int, error) {
	out, err := newGitDir(worktree).run(ctx, "status", "--porcelain", "--no-renames", "--ignore-submodules", "--untracked-files=all")
	if err != nil || out == "" {
		return 0, err
	}
	return strings.Count(out, "\n") + 1, nil
}

// HeadCommit returns the full SHA of HEAD in worktree, or "" if HEAD cannot be resolved.
func HeadCommit(ctx context.Context, worktree string) (string, error) {
	return newGitDir(worktree).run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
}

// Canonical is a path without symlinks, as repo and worktree records keep it.
func Canonical(path string) string { return canonical(path) }
