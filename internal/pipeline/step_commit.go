package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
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
		sum := sha256.Sum256([]byte(to))
		return "link " + hex.EncodeToString(sum[:12]), err
	case !info.Mode().IsRegular():
		return info.Mode().String(), nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrPermission) {
		return "cannot be read", nil // git says so too, if it is to be committed
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	kind := "file "
	if info.Mode()&0o100 != 0 {
		kind = "program "
	}
	return kind + hex.EncodeToString(h.Sum(nil)[:12]), nil
}

func gitTrouble(command, out string, err error) error {
	if out = strings.TrimSpace(out); out != "" {
		return fmt.Errorf("commitAfterStep: git %s failed: %w\n%s", command, err, truncate(out, 2000))
	}
	return fmt.Errorf("commitAfterStep: git %s failed: %w", command, err)
}

// filesBefore is the property of a run with the files that were changed before it.
const filesBefore = "filesBefore"

// notedFiles is what was changed in one worktree when a run began to use it. It is part of the
// run record, so it is still there after a restart.
type notedFiles struct {
	Worktree string            `json:"worktree"`
	At       time.Time         `json:"at"`
	Files    map[string]string `json:"files"` // by path: the start of a hash, never the content
}

// runFiles commits what the steps of a run changed, and nothing else.
type runFiles struct {
	store  *store.Store
	run    domain.Ref
	began  time.Time
	runner GitRunner // nil when nothing is to be noted
	noted  []notedFiles
}

// newRunFiles takes over what the run has noted already. A run without a step that commits notes
// nothing, and so does one that BRIGHT_NO_EXEC=1 keeps from running git.
func newRunFiles(ctx context.Context, st *store.Store, run domain.Ref, steps []StepSpec, runner GitRunner) (*runFiles, error) {
	r := &runFiles{store: st, run: run}
	if !slices.ContainsFunc(steps, func(s StepSpec) bool { return s.CommitAfterStep }) {
		return r, nil
	}
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return r, nil
		}
		runner = defaultGitRunner
	}
	rec, err := st.Get(ctx, run)
	if err != nil {
		return nil, err
	}
	r.runner, r.began = runner, rec.CreatedAt
	if old, ok := rec.Props[filesBefore]; ok {
		raw, err := json.Marshal(old)
		if err == nil {
			err = json.Unmarshal(raw, &r.noted)
		}
		if err != nil {
			return nil, fmt.Errorf("read which files were changed before the run: %w", err)
		}
	}
	return r, nil
}

func (r *runFiles) in(top string) (notedFiles, bool) {
	i := slices.IndexFunc(r.noted, func(n notedFiles) bool { return n.Worktree == top })
	if i < 0 {
		return notedFiles{}, false
	}
	return r.noted[i], true
}

// note writes down which files are changed already, when the run comes to a worktree for the
// first time. They can be the work of someone else.
func (r *runFiles) note(ctx context.Context, cwd string, commits bool) error {
	if r.runner == nil {
		return nil
	}
	top, err := r.runner(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		if commits {
			return gitTrouble("rev-parse", top, err)
		}
		return nil // no repo here, and this step does not need one
	}
	top = strings.TrimSpace(top)
	if _, ok := r.in(top); ok {
		return nil
	}
	n := notedFiles{Worktree: top, At: time.Now().UTC(), Files: map[string]string{}}
	// A step can make a worktree, work in it, and register it last. All in it is from this run.
	if !r.madeSince(top) {
		now, err := readUncommitted(ctx, cwd, r.runner)
		if err != nil {
			return err
		}
		n.Files = now.files
	}
	noted := append(slices.Clone(r.noted), n)
	if _, err := r.store.Patch(store.Automatic(ctx), r.run, map[string]any{filesBefore: noted}); err != nil {
		return fmt.Errorf("note which files were changed before the run: %w", err)
	}
	r.noted = noted
	return nil
}

// madeSince reports whether a worktree was added after the run began: git writes its .git file
// then, and leaves it alone afterwards.
func (r *runFiles) madeSince(top string) bool {
	info, err := os.Lstat(filepath.Join(top, ".git"))
	return err == nil && info.Mode().IsRegular() && info.ModTime().After(r.began)
}

// commit commits every file that is changed now and was not before the run, whichever of its
// steps did it. left are files that were changed before the run and again since: nobody can tell
// whose lines are whose, so they stay as they are, not committed. The repo's own hooks run, and
// can refuse.
func (r *runFiles) commit(ctx context.Context, cwd, msg string) (committed bool, left []string, err error) {
	if r.runner == nil {
		return false, nil, nil
	}
	now, err := readUncommitted(ctx, cwd, r.runner)
	if err != nil {
		return false, nil, err
	}
	before, ok := r.in(now.top)
	if !ok {
		return false, nil, fmt.Errorf("commitAfterStep: nobody noted what was changed in %s before the run", now.top)
	}
	var files, fresh []string
	for path, state := range now.files {
		old, known := before.Files[path]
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
		if out, err := r.git(ctx, cwd, fresh, "add"); err != nil {
			return false, left, gitTrouble("add", out, err)
		}
	}
	// --only leaves out what someone else has staged.
	if out, err := r.git(ctx, cwd, files, "commit", "--only", "-m", msg); err != nil {
		if len(fresh) > 0 {
			_, _ = r.git(ctx, cwd, fresh, "rm", "--cached", "--force", "--quiet")
		}
		return false, left, gitTrouble("commit", out, err)
	}
	return true, left, nil
}

// git runs a command on exactly these files. They go in a file: there can be thousands.
func (r *runFiles) git(ctx context.Context, cwd string, files []string, args ...string) (string, error) {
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
	return r.runner(ctx, cwd, append(args, "--pathspec-from-file="+f.Name(), "--pathspec-file-nul")...)
}

// leftOutText says which files are not in the commit of a step, and why.
func leftOutText(files []string) string {
	const most = 10
	names := strings.Join(files[:min(len(files), most)], ", ")
	if len(files) > most {
		names += fmt.Sprintf(" and %d more", len(files)-most)
	}
	return "Not in the commit of this step: " + names + ". Changed before this run and again since, so it can hold work of someone else. It is still on disk, not committed."
}
