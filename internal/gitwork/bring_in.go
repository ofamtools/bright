package gitwork

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// commitLock is the lock that a commit after a step of a pipeline takes too, so that the two do
// not mix.
const commitLock = "bright-commit.lock"

const lockWait = 30 * time.Second

func (r *Repo) lock(ctx context.Context, admin string) (unlock func(), err error) {
	return lockFile(ctx, filepath.Join(admin, commitLock), lockWait, "something else is committing in "+r.dir)
}

// lockFile waits for a lock that goes with the program that has it.
func lockFile(ctx context.Context, name string, wait time.Duration, busy string) (unlock func(), err error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("%s: %w", busy, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// underWay is what git is in the middle of in this folder, besides a merge.
func underWay(admin string) error {
	for name, what := range map[string]string{
		"rebase-merge": "a rebase", "rebase-apply": "a rebase", "CHERRY_PICK_HEAD": "a cherry-pick", "REVERT_HEAD": "a revert", "BISECT_LOG": "a bisect",
	} {
		if _, err := os.Lstat(filepath.Join(admin, name)); err == nil {
			return fmt.Errorf("%s is not finished in this folder: finish or abort it first", what)
		}
	}
	return nil
}

// inFolder is the repo from the top of its checkout, for one that writes there alone.
func (r *Repo) inFolder(ctx context.Context) (in *Repo, top, admin string, unlock func(), err error) {
	if top, admin, err = r.top(ctx); err != nil {
		return nil, "", "", nil, err
	}
	in = r.at(top)
	if unlock, err = in.lock(ctx, admin); err != nil {
		return nil, "", "", nil, err
	}
	if err = underWay(admin); err != nil {
		unlock()
		return nil, "", "", nil, err
	}
	return in, top, admin, unlock, nil
}

// BringIn merges a branch into the one that the folder is on. When the two clash, why says so, and
// marked are the files, of which there can be none: then the merge stays open, with the places
// marked, until FinishMerge. A merge of the same branch that is open already is not begun again.
// Nothing begins in a folder in which something is not committed.
func (r *Repo) BringIn(ctx context.Context, from string) (marked []string, why string, err error) {
	r, top, _, unlock, err := r.inFolder(ctx)
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	what, err := r.base(ctx, from)
	if err != nil {
		return nil, "", err
	}
	head, err := r.Head(ctx)
	if err != nil {
		return nil, "", err
	}
	if open := r.commitOf(ctx, "MERGE_HEAD"); open != "" {
		if !r.contains(ctx, open, what.commit) {
			return nil, "", fmt.Errorf("a merge of something else than %s is open in %s: finish or abort it first", what.name, top)
		}
		_, k, err := r.repeat(ctx, head, open)
		if err != nil || k == nil {
			return nil, "", err
		}
		return k.files(), k.why(), nil
	}
	branch, err := r.git(ctx, "symbolic-ref", "--short", "--quiet", "HEAD")
	if err != nil {
		return nil, "", errors.New("this folder is on no branch, so there is nothing to bring it into")
	}
	files, err := r.open(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(files) > 0 {
		return nil, "", fmt.Errorf("nothing is merged, because this is not committed in %s: %s", top, some(files))
	}
	if r.contains(ctx, what.commit, head) {
		return nil, "", nil
	}
	b, err := r.bench(ctx, head, true)
	if err != nil {
		return nil, "", err
	}
	defer b.close()
	tree, k, err := b.mergeTree(ctx, head, what.commit)
	if err != nil {
		return nil, "", err
	}
	if err := r.nothingInTheWay(ctx, top, head, tree); err != nil {
		return nil, "", err
	}
	message := "Merge " + what.name + " into " + branch
	if k == nil {
		to := what.commit
		if !r.contains(ctx, head, to) {
			if to, err = b.commit(ctx, tree, message, head, what.commit); err != nil {
				return nil, "", err
			}
		}
		return nil, "", r.forward(ctx, branch, to)
	}
	_, merr := r.run(ctx, plainMerge(branch), "-c", "rerere.enabled=false", "-c", "merge.conflictStyle=merge", "merge", "--no-ff", "--no-commit", "--no-edit", "--no-squash",
		"--no-autostash", "--no-verify-signatures", "--strategy=ort", "-m", message, what.commit)
	if r.commitOf(ctx, "MERGE_HEAD") != what.commit {
		return nil, "", errors.Join(errors.New("nothing is merged"), merr)
	}
	// .git/info/attributes counts in a merge on disk, and git has no way around it.
	left, err := r.git(ctx, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, "", err
	}
	for _, path := range k.files() {
		if !slices.Contains(nulList(left), path) {
			_, aerr := r.git(context.WithoutCancel(ctx), "merge", "--abort")
			return nil, "", errors.Join(fmt.Errorf("nothing is merged: both sides changed %s, and something that is in no commit, such as .git/info/attributes, makes git put that together without a word", path), aerr)
		}
	}
	return k.files(), k.why(), nil
}

// plainMerge leaves out what the user set for merges into this branch: it must not change what comes out.
func plainMerge(branch string) call {
	return call{env: []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=branch." + branch + ".mergeoptions", "GIT_CONFIG_VALUE_0="}}
}

// forward takes the folder and its branch on to a commit that has all of it.
func (r *Repo) forward(ctx context.Context, branch, to string) error {
	_, err := r.run(ctx, plainMerge(branch), "merge", "--ff-only", "--quiet", "--no-autostash", "--no-overwrite-ignore", "--no-verify-signatures", to)
	return err
}

// repeat makes a merge once more, without writing into the repo.
func (r *Repo) repeat(ctx context.Context, ours, theirs string) (tree string, k *knot, err error) {
	b, err := r.bench(ctx, ours, false)
	if err != nil {
		return "", nil, err
	}
	defer b.close()
	return b.mergeTree(ctx, ours, theirs)
}

// nothingInTheWay looks for files that git would write over without a word: those that it ignores,
// and those that it was told not to look at.
func (r *Repo) nothingInTheWay(ctx context.Context, top, head, tree string) error {
	added, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--diff-filter=A", head, tree)
	if err != nil {
		return err
	}
	changed, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--diff-filter=MTD", head, tree)
	if err != nil {
		return err
	}
	list, err := r.git(ctx, "ls-files", "-z", "-v")
	if err != nil {
		return err
	}
	// In lower case, because on a Mac a file that changes only that is in its own way.
	tracked, unseen := map[string]bool{}, map[string]bool{}
	for _, line := range nulList(list) {
		if len(line) < 3 {
			continue
		}
		tracked[strings.ToLower(line[2:])] = true
		if line[0] == 'S' || line[0] >= 'a' && line[0] <= 'z' {
			unseen[line[2:]] = true
		}
	}
	var bad []string
	for _, path := range nulList(added) {
		for at := path; at != "."; at = filepath.Dir(at) {
			fi, err := os.Lstat(filepath.Join(top, at))
			switch {
			case err != nil:
			case !fi.IsDir() && !tracked[strings.ToLower(at)]:
				bad = append(bad, at)
			case fi.IsDir() && at == path: // a folder becomes a file
				bad = append(bad, unknownIn(top, at, tracked)...)
			}
		}
	}
	for _, path := range nulList(changed) {
		if _, err := os.Lstat(filepath.Join(top, path)); err == nil && unseen[path] {
			bad = append(bad, path)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return fmt.Errorf("nothing is merged, because the merge would write over files that git does not look after here: %s. Move them away first", some(slices.Compact(bad)))
	}
	return nil
}

func unknownIn(top, dir string, tracked map[string]bool) (files []string) {
	_ = filepath.WalkDir(filepath.Join(top, dir), func(at string, d fs.DirEntry, err error) error {
		if rel, rerr := filepath.Rel(top, at); rerr == nil && (err != nil || !d.IsDir() && !tracked[strings.ToLower(rel)]) {
			files = append(files, rel)
		}
		return nil
	})
	return files
}

// FinishMerge makes the commit of the merge that is open in the folder, with all that was changed
// in its files. It refuses while a mark is left. Without an open merge it is the commit there is,
// after the same look at the last merge: an agent can have committed it with marks in it.
func (r *Repo) FinishMerge(ctx context.Context) (commit string, err error) {
	r, top, admin, unlock, err := r.inFolder(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	raw, err := os.ReadFile(filepath.Join(admin, "MERGE_HEAD"))
	if errors.Is(err, os.ErrNotExist) {
		return r.finished(ctx)
	}
	if err != nil {
		return "", err
	}
	theirs := strings.Fields(string(raw))
	if len(theirs) != 1 {
		return "", errors.New("more than one branch is being merged here at once: finish that by hand")
	}
	head, err := r.Head(ctx)
	if err != nil {
		return "", err
	}
	left, err := r.leftOpen(ctx, head, theirs[0], func(path string) (string, bool) {
		full := filepath.Join(top, path)
		if fi, err := os.Lstat(full); err != nil || fi.IsDir() {
			return "", false
		} else if !fi.Mode().IsRegular() {
			return "", true
		}
		raw, err := os.ReadFile(full)
		return string(raw), err == nil
	})
	if err != nil {
		return "", err
	}
	if len(left) > 0 {
		return "", fmt.Errorf("the merge is not finished: %s", strings.Join(left, "; "))
	}
	added, err := r.git(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	if files := nulList(added); len(files) > 0 {
		return "", fmt.Errorf("the merge is not finished: git does not know these new files. git add them, or delete them: %s", some(files))
	}
	if _, err := r.git(ctx, "add", "--update", "--", ":/"); err != nil {
		return "", err
	}
	if _, err := r.git(ctx, "commit", "--quiet", "--no-edit", "--cleanup=strip", "--no-gpg-sign"); err != nil {
		return "", err
	}
	return r.Head(ctx)
}

// finished is the commit of the folder when no merge is open.
func (r *Repo) finished(ctx context.Context) (string, error) {
	files, err := r.open(ctx)
	if err != nil {
		return "", err
	}
	if len(files) > 0 {
		return "", fmt.Errorf("no merge is open here, and this is not committed: %s", some(files))
	}
	last, err := r.git(ctx, "rev-list", "--first-parent", "--merges", "--max-count=1", "--parents", "HEAD")
	if err != nil {
		return "", err
	}
	if f := strings.Fields(last); len(f) == 3 {
		left, err := r.leftOpen(ctx, f[1], f[2], func(path string) (string, bool) {
			text, err := r.git(ctx, "cat-file", "blob", "HEAD:"+path)
			return text, err == nil
		})
		if err == nil && len(left) > 0 { // an old merge that git cannot repeat stops nothing
			return "", fmt.Errorf("the last merge is committed, but not finished: %s", strings.Join(left, "; "))
		}
	}
	return r.Head(ctx)
}

// leftOpen says what is not decided yet in a merge of two commits. It asks git once more where
// they clash, so a file counts also after somebody told git that it is done.
func (r *Repo) leftOpen(ctx context.Context, ours, theirs string, now func(path string) (string, bool)) ([]string, error) {
	b, err := r.bench(ctx, ours, false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	tree, k, err := b.mergeTree(ctx, ours, theirs)
	if err != nil {
		return nil, err
	}
	var clashes []string
	if k != nil {
		clashes = k.files()
	}
	list, err := r.git(ctx, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, err
	}
	unmerged := nulList(list)
	for _, path := range unmerged {
		if !slices.Contains(clashes, path) {
			clashes = append(clashes, path)
		}
	}
	var out []string
	for _, path := range clashes {
		text, there := now(path)
		if !there {
			continue // it was taken out, and that is an answer too
		}
		mine, other := marks(b.text(ctx, ours, path)), marks(b.text(ctx, theirs, path))
		more := func(text string) bool { // than the two sides had themselves
			for i, n := range marks(text) {
				if n > mine[i]+other[i] {
					return true
				}
			}
			return false
		}
		switch {
		case more(text):
			out = append(out, "marks are left in "+path)
		case slices.Contains(unmerged, path) && !more(b.text(ctx, tree, path)):
			out = append(out, "git cannot mark the place in "+path+": keep it with git add, or take it out with git rm")
		}
	}
	return out, nil
}

// marks counts the lines that git marks a clash with, by kind.
func marks(text string) (n [4]int) {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for i, sign := range []string{"<", "|", ">", "="} {
			rest := strings.TrimLeft(line, sign)
			if len(line)-len(rest) >= 7 && (rest == "" || rest[0] == ' ' && sign != "=") {
				n[i]++
			}
		}
	}
	return n
}
