package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bright/internal/domain"
)

// uncommitted are the files of a worktree that are changed and not committed, at one moment.
type uncommitted struct {
	top   string            // the top folder
	files map[string]string // by path from the top: what is on disk, or "" for a file that is gone
	fresh map[string]bool   // files that git does not follow yet
}

// readUncommitted asks git which files are changed, and reads them. The branch line that it asks
// for too keeps the first entry whole, whatever the runner trims.
func readUncommitted(ctx context.Context, cwd string, runner GitRunner) (uncommitted, error) {
	u := uncommitted{files: map[string]string{}, fresh: map[string]bool{}}
	top, err := runner(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return u, gitTrouble("rev-parse", top, err)
	}
	u.top = strings.TrimSpace(top)
	out, err := runner(ctx, cwd, "status", "--porcelain", "--branch", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return u, gitTrouble("status", out, err)
	}
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) < 4 || strings.HasPrefix(entry, "## ") {
			continue
		}
		path := entry[3:]
		if u.files[path], err = onDisk(filepath.Join(u.top, path)); err != nil {
			return u, err
		}
		if entry[:2] == "??" {
			u.fresh[path] = true
		}
	}
	return u, nil
}

// onDisk is a short text that changes with the content and the mode of a file.
func onDisk(path string) (string, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", nil
	case err != nil:
		return "", err
	case info.Mode()&os.ModeSymlink != 0:
		to, err := os.Readlink(path)
		return "link " + to, err
	case !info.Mode().IsRegular():
		return info.Mode().String(), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%v %s", info.Mode()&0o100 != 0, hex.EncodeToString(h.Sum(nil))), nil
}

func gitTrouble(command, out string, err error) error {
	if out = strings.TrimSpace(out); out != "" {
		return fmt.Errorf("commitAfterStep: git %s failed: %w\n%s", command, err, truncate(out, 2000))
	}
	return fmt.Errorf("commitAfterStep: git %s failed: %w", command, err)
}

// StepCommit commits what a step changed, and nothing else. It is made before the step.
type StepCommit struct {
	cwd    string
	runner GitRunner
	before uncommitted
}

// BeginStepCommit notes which files are changed already. They can be the work of someone else.
// It is nil when BRIGHT_NO_EXEC=1 keeps the default runner from running git.
func BeginStepCommit(ctx context.Context, cwd string, runner GitRunner) (*StepCommit, error) {
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return nil, nil
		}
		runner = defaultGitRunner
	}
	s := &StepCommit{cwd: domain.ResolveCwd(cwd), runner: runner}
	var err error
	s.before, err = readUncommitted(ctx, s.cwd, runner)
	return s, err
}

// Commit commits the files that were not changed before the step and are now. left are files that
// were changed before and again since: nobody can tell whose lines are whose, so they stay as
// they are, not committed. The repo's own hooks run, and can refuse.
func (s *StepCommit) Commit(ctx context.Context, msg string) (committed bool, left []string, err error) {
	if s == nil {
		return false, nil, nil
	}
	now, err := readUncommitted(ctx, s.cwd, s.runner)
	if err != nil {
		return false, nil, err
	}
	var files, fresh []string
	for path, state := range now.files {
		old, known := s.before.files[path]
		switch {
		case known && old != state, strings.HasSuffix(path, "/"): // or a repo inside this one
			left = append(left, path)
		case known:
		default:
			files = append(files, path)
			if now.fresh[path] {
				fresh = append(fresh, path)
			}
		}
	}
	slices.Sort(left)
	if len(files) == 0 {
		return false, left, nil
	}
	if len(fresh) > 0 {
		if out, err := s.git(ctx, fresh, "add"); err != nil {
			return false, left, gitTrouble("add", out, err)
		}
	}
	// --only leaves out what someone else has staged.
	if out, err := s.git(ctx, files, "commit", "--only", "-m", msg); err != nil {
		if len(fresh) > 0 {
			_, _ = s.git(ctx, fresh, "rm", "--cached", "--force", "--quiet")
		}
		return false, left, gitTrouble("commit", out, err)
	}
	return true, left, nil
}

// git runs a command on exactly these files. They go in a file: there can be thousands.
func (s *StepCommit) git(ctx context.Context, files []string, args ...string) (string, error) {
	f, err := os.CreateTemp("", "bright-step-files-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	slices.Sort(files)
	for _, path := range files {
		if _, err := f.WriteString(":(top,literal)" + path + "\x00"); err != nil {
			f.Close()
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return s.runner(ctx, s.cwd, append(args, "--pathspec-from-file="+f.Name(), "--pathspec-file-nul")...)
}

// leftOutText says which files are not in the commit of a step, and why.
func leftOutText(files []string) string {
	const most = 10
	names := strings.Join(files[:min(len(files), most)], ", ")
	if len(files) > most {
		names += fmt.Sprintf(" and %d more", len(files)-most)
	}
	return "Not in the commit of this step: " + names + ". Changed before the step and again in it, so it can hold work of someone else. It is still on disk, not committed."
}
