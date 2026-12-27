package gitwork

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// mainFolder is the main checkout of the repo, for one that writes there alone. branch is the main
// branch, open there, head is its commit, and to is the one that origin has, as it was last seen here.
type mainFolder struct {
	in         *Repo
	top, admin string
	branch     string
	head, to   string
}

func (m mainFolder) repo() *Repo    { return m.in }
func (m mainFolder) folder() string { return m.top }
func (m mainFolder) index() string  { return filepath.Join(m.admin, "index") }
func (m mainFolder) name() string   { return m.branch }
func (m mainFolder) at() string     { return m.head }
func (m mainFolder) next() string   { return m.to }

func (r *Repo) mainFolder(ctx context.Context) (m mainFolder, unlock func(), err error) {
	name, err := r.mainBranch(ctx)
	if err != nil {
		return m, nil, err
	}
	branch, ok := strings.CutPrefix(name, remote+"/")
	if !ok {
		return m, nil, fmt.Errorf("%s has no branch %s that it could follow", remote, name)
	}
	all, err := r.checkouts(ctx)
	if err != nil {
		return m, nil, err
	}
	if on := all[0].on(); on != branch {
		if on == "" {
			on = "no branch"
		}
		return m, nil, fmt.Errorf("it is on %s and not on %s", on, branch)
	}
	in, top, admin, unlock, err := r.at(all[0].path()).inFolder(ctx)
	if err != nil {
		return m, nil, err
	}
	to := in.commitOf(ctx, "refs/remotes/"+name)
	head, err := in.Head(ctx)
	if err == nil && to == "" {
		err = fmt.Errorf("%s cannot be read", name)
	}
	if err == nil && in.commitOf(ctx, "MERGE_HEAD") != "" {
		err = errors.New("a merge is not finished in this folder: finish or abort it first")
	}
	if err != nil {
		unlock()
		return m, nil, err
	}
	return mainFolder{in: in, top: top, admin: admin, branch: branch, head: head, to: to}, unlock, nil
}

// MoveOn takes the main folder of the repo to the main branch of origin, as it was last seen here.
// What is not saved there stays, and when it is in the way, nothing changes.
func (r *Repo) MoveOn(ctx context.Context) error {
	m, unlock, err := r.mainFolder(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	r = m.repo()
	if r.contains(ctx, m.next(), m.at()) {
		return nil
	}
	if !r.contains(ctx, m.at(), m.next()) {
		return fmt.Errorf("%s has commits that %s lacks", m.name(), remote)
	}
	if err := r.nothingInTheWay(ctx, m.folder(), m.at(), m.next()); err != nil {
		return err
	}
	return r.forward(ctx, m.name(), m.next())
}

// SaveAndMoveOn does the same after it put all that is not saved in the main folder, and the commits
// that only it has, on a new branch. The name of that is empty when there was nothing to save.
// Files that were changed within quiet are taken for the work of somebody who is at it.
//
// The branch is there before a file is touched. Until the end the index is a copy, and it stands
// where git has its lock, so no other git command changes anything meanwhile. Git itself refuses
// to write over a file that is not as it was saved.
func (r *Repo) SaveAndMoveOn(ctx context.Context, name string, quiet time.Duration) (branch string, err error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	m, unlock, err := r.mainFolder(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	r = m.repo()
	if r.contains(ctx, m.next(), m.at()) {
		return "", nil
	}
	lock := m.index() + ".lock"
	if err := copyNew(m.index(), lock); errors.Is(err, os.ErrExist) {
		return "", errors.New("another git command is at work in this folder, or was cut off: " + lock)
	} else if err != nil {
		return "", err
	}
	mine := true
	defer func() {
		if mine {
			_ = os.Remove(lock)
		}
	}()
	r.index = lock

	commit, tree, err := r.saveAll(ctx, m, quiet)
	if err != nil {
		return "", err
	}
	// What was saved counts here, not the last commit: a file can have left the index and be ignored now.
	if err := r.nothingInTheWay(ctx, m.folder(), tree, m.next()); err != nil {
		return "", err
	}
	if !r.contains(ctx, commit, m.next()) {
		branch = name
		for i := 2; r.commitOf(ctx, "refs/heads/"+branch) != "" && i < 100; i++ {
			branch = fmt.Sprintf("%s-%d", name, i)
		}
		if _, err := r.git(ctx, "update-ref", "-m", "bright: saved from the main folder", "refs/heads/"+branch, commit, strings.Repeat("0", len(commit))); err != nil {
			return "", err
		}
	}
	ctx = context.WithoutCancel(ctx) // from here on it goes to an end
	if _, err := r.git(ctx, "read-tree", "-m", "-u", "--no-recurse-submodules", tree, m.next()); err != nil {
		return "", r.takeBack(ctx, branch, commit, err)
	}
	if _, err := r.git(ctx, "update-ref", "-m", "bright: moved on to "+remote+"/"+m.name(), "HEAD", m.next(), m.at()); err != nil {
		_, back := r.git(ctx, "read-tree", "-m", "-u", "--no-recurse-submodules", m.next(), tree)
		return "", r.takeBack(ctx, branch, commit, errors.Join(err, back))
	}
	if err := os.Rename(lock, m.index()); err != nil {
		return branch, err
	}
	mine = false
	return branch, nil
}

// takeBack removes the new branch when every file is still as it was, and else says where the work is.
func (r *Repo) takeBack(ctx context.Context, branch, commit string, why error) error {
	why = fmt.Errorf("the folder was not moved on: %w", why)
	if branch == "" {
		return why
	}
	_, _ = r.git(ctx, "update-index", "-q", "--refresh")
	if r.ok(ctx, "diff-files", "--quiet") && r.ok(ctx, "diff-index", "--cached", "--quiet", commit, "--") {
		if _, err := r.git(ctx, "update-ref", "-d", "refs/heads/"+branch, commit); err == nil {
			return why
		}
	}
	return fmt.Errorf("%w. What was not saved is on the branch %s", why, branch)
}

// saveAll commits what is not saved, without a change to a file or a branch. What was staged and is
// different on the disk gets a commit of its own below. The index has everything afterwards.
func (r *Repo) saveAll(ctx context.Context, m mainFolder, quiet time.Duration) (commit, tree string, err error) {
	staged, err := r.git(ctx, "write-tree")
	if err != nil {
		return "", "", fmt.Errorf("what is staged cannot be saved: %w", err)
	}
	files, err := r.notStaged(ctx, m.folder(), quiet)
	if err != nil {
		return "", "", err
	}
	if len(files) > 0 {
		all := call{stdin: strings.Join(files, "\x00") + "\x00", env: []string{"GIT_LITERAL_PATHSPECS=1"}}
		if _, err := r.run(ctx, all, "add", "-A", "-f", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", "", err
		}
	}
	_, _ = r.git(ctx, "update-index", "-q", "--refresh") // it fails for files that are not up to date, and read-tree says that better
	if tree, err = r.git(ctx, "write-tree"); err != nil {
		return "", "", err
	}
	commit = m.at()
	last, err := r.git(ctx, "rev-parse", "--verify", commit+"^{tree}")
	if err != nil {
		return "", "", err
	}
	save := func(tree, message string) error {
		if err == nil && tree != last {
			commit, err = r.git(ctx, "commit-tree", tree, "-p", commit, "-m", message)
			last = tree
		}
		return err
	}
	if staged != tree {
		_ = save(staged, "What was staged in the main folder")
	}
	if err = save(tree, "Unsaved work from the main folder"); err != nil {
		return "", "", err
	}
	return commit, tree, nil
}

// notStaged are the files that are different on the disk. A folder that is a git repo of its own
// is left where it is.
func (r *Repo) notStaged(ctx context.Context, top string, quiet time.Duration) ([]string, error) {
	out, err := r.git(ctx, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range nulList(out) {
		if len(line) < 4 || strings.HasSuffix(line, "/") {
			continue
		}
		path := line[3:]
		if info, err := os.Lstat(filepath.Join(top, path)); err == nil {
			if age := time.Since(info.ModTime()); age < quiet && age > -quiet {
				return nil, fmt.Errorf("%s was changed a moment ago, so somebody may be at work on it. Nothing was done: try it again later", path)
			}
		}
		if line[1] != ' ' {
			files = append(files, path)
		}
	}
	return files, nil
}

// copyNew copies a file to a name that must not be there yet.
func copyNew(from, to string) error {
	raw, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(to)
	}
	return err
}
