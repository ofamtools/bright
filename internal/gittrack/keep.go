package gittrack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// KeptRefs is where copies are kept in the git store of a repo. They are no branches, and a
// normal push does not send them. Nothing removes them yet.
const KeptRefs = "refs/bright/kept/"

const keepTimeout = 5 * time.Minute // for one git command; a large file takes long to pack

// Unsaved is what is lost when a worktree and its branch are removed by force.
type Unsaved struct {
	Files, Added, Removed int
	Ignored               int // files and folders that git ignores: they are never kept
	Commits               int // of the branch, and in no other place that it was to be merged into
}

// Any reports whether there is something to keep.
func (u Unsaved) Any() bool { return u.Files > 0 || u.Commits > 0 }

// Kept says where a copy is.
type Kept struct {
	What    Unsaved
	Ref     string   // the start of the names of its refs
	Restore []string // the git commands that bring everything back
}

// WhatIsUnsaved reads what a forced removal of the worktree and the branch would lose.
func WhatIsUnsaved(ctx context.Context, worktree, branch, base string) (Unsaved, error) {
	k, err := openKeeper(ctx, worktree, branch, base)
	if err != nil {
		return Unsaved{}, err
	}
	return k.unsaved(ctx)
}

// Keep copies the files of a worktree that are not committed, and the tips that are not in base,
// into the git store of its repo. name tells the copy apart from others. When Keep returns an
// error the worktree is as it was, and must not be removed.
func Keep(ctx context.Context, worktree, branch, base, name string) (Kept, error) {
	k, err := openKeeper(ctx, worktree, branch, base)
	if err != nil {
		return Kept{}, err
	}
	return k.keep(ctx, name)
}

func (k keeper) keep(ctx context.Context, name string) (Kept, error) {
	what, err := k.unsaved(ctx)
	if err != nil || !what.Any() {
		return Kept{What: what}, err
	}
	tips, err := k.tips(ctx)
	if err != nil {
		return Kept{}, err
	}
	kept := Kept{What: what, Ref: KeptRefs + refName(name) + "-" + time.Now().UTC().Format("20060102-150405.000")}
	refs := map[string]string{}
	var files map[string]diskFile
	if what.Files > 0 {
		if files, err = k.changed(ctx, true); err != nil {
			return Kept{}, err
		}
		if refs[kept.Ref+"/files"], err = k.commit(ctx, files, tips.head); err != nil {
			return Kept{}, err
		}
	}
	if tips.branchOpen {
		refs[kept.Ref+"/branch"] = tips.branch
	}
	if tips.headOpen {
		refs[kept.Ref+"/head"] = tips.head
	}
	if err := k.write(ctx, refs); err != nil {
		return Kept{}, err
	}
	// An agent can have gone on while the copy was made.
	if err := k.check(ctx, refs, files, tips); err != nil {
		return Kept{}, fmt.Errorf("%w; what was copied is under %s", err, kept.Ref)
	}
	kept.Restore = k.restore(kept.Ref, refs)
	return kept, nil
}

// restore are the commands that undo the removal of the worktree and its branch.
func (k keeper) restore(start string, refs map[string]string) []string {
	git, name := "git -C "+shellWord(k.repo), k.path+"-kept"
	var out []string
	if ref := start + "/files"; refs[ref] != "" {
		out = append(out, fmt.Sprintf("%s worktree add --detach %s %s", git, shellWord(name), ref))
	}
	if ref := start + "/branch"; refs[ref] != "" {
		out = append(out, fmt.Sprintf("%s branch %s %s", git, shellWord(k.branch), ref))
	}
	if ref := start + "/head"; refs[ref] != "" {
		out = append(out, fmt.Sprintf("%s branch %s %s", git, shellWord(filepath.Base(name)), ref))
	}
	return out
}

// keeper reads one worktree and writes only into the git store.
type keeper struct {
	git          gitDir
	path         string // the worktree
	repo         string // the main checkout, or the store of a bare repo
	branch, base string
}

func openKeeper(ctx context.Context, worktree, branch, base string) (keeper, error) {
	top, err := newGitDir(worktree).output(ctx, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return keeper{}, err
	}
	path := strings.TrimSuffix(top, "\n")
	if canonical(path) != canonical(worktree) {
		return keeper{}, fmt.Errorf("%s is not a worktree of its own, but a folder in %s", worktree, path)
	}
	common, err := newGitDir(path).output(ctx, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return keeper{}, err
	}
	repo := strings.TrimSuffix(common, "\n")
	if filepath.Base(repo) == ".git" {
		repo = filepath.Dir(repo)
	}
	return keeper{git: newGitDir(path), path: path, repo: repo, branch: branch, base: base}, nil
}

// output is what a command prints, to the byte. stdin may be empty.
func (g gitDir) output(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, keepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.path}, args...)...)
	cmd.Env, cmd.WaitDelay = g.env, time.Second
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return "", fmt.Errorf("git %s: %s", args[0], text)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

func (g gitDir) with(env ...string) gitDir {
	g.env = append(slices.Clone(g.env), env...)
	return g
}

// tips are the commits that a removal can lose.
type tips struct {
	head, branch         string // empty when there is none
	headOpen, branchOpen bool   // not in base
}

func (k keeper) tips(ctx context.Context) (tips, error) {
	t := tips{head: k.commitOf(ctx, "HEAD")}
	if k.branch != "" && k.branch != k.base {
		t.branch = k.commitOf(ctx, "refs/heads/"+k.branch)
	}
	t.branchOpen = t.branch != "" && !k.merged(ctx, t.branch)
	if t.head != "" && t.head != t.branch && !k.git.ok(ctx, "symbolic-ref", "--quiet", "HEAD") {
		held, err := k.git.output(ctx, "", "for-each-ref", "--contains="+t.head, "--count=1", "refs/heads", "refs/remotes", "refs/tags")
		if err != nil {
			return t, err
		}
		// The branch that goes too does not hold it.
		t.headOpen = held == "" || t.branch != "" && !k.merged(ctx, t.head)
	}
	return t, nil
}

func (k keeper) commitOf(ctx context.Context, name string) string {
	out, _ := k.git.run(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	return out
}

// merged reports whether base has a commit. When git cannot tell, it counts as not merged.
func (k keeper) merged(ctx context.Context, commit string) bool {
	return k.base != "" && k.git.ok(ctx, "merge-base", "--is-ancestor", commit, k.base)
}

func (k keeper) unsaved(ctx context.Context) (Unsaved, error) {
	var u Unsaved
	files, err := k.changed(ctx, false)
	if err != nil {
		return u, err
	}
	u.Files = len(files)
	for _, f := range files {
		if f.added {
			u.Added += f.lines
		}
	}
	if head := k.commitOf(ctx, "HEAD"); head != "" {
		stat, err := k.git.output(ctx, "", "diff", "--numstat", "--no-renames", "--no-ext-diff", "--ignore-submodules", "-z", head, "--")
		if err != nil {
			return u, err
		}
		for line := range strings.SplitSeq(stat, "\x00") {
			cells := strings.SplitN(line, "\t", 3)
			if len(cells) < 3 || files[cells[2]].added {
				continue
			}
			plus, _ := strconv.Atoi(cells[0]) // "-" for a file that is not text
			minus, _ := strconv.Atoi(cells[1])
			u.Added, u.Removed = u.Added+plus, u.Removed+minus
		}
	}
	ignored, err := k.git.output(ctx, "", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return u, err
	}
	u.Ignored = strings.Count(ignored, "\x00")

	t, err := k.tips(ctx)
	if err != nil {
		return u, err
	}
	args := []string{"rev-list", "--count"}
	if t.branchOpen {
		args = append(args, t.branch)
	}
	if t.headOpen {
		args = append(args, t.head)
	}
	if len(args) == 2 {
		return u, nil
	}
	if base := k.commitOf(ctx, k.base); k.base != "" && base != "" {
		args = append(args, "--not", base)
	}
	n, err := k.git.run(ctx, args...)
	if err != nil {
		return u, err
	}
	u.Commits, err = strconv.Atoi(n)
	return u, err
}

// diskFile is a changed file as it is on disk.
type diskFile struct {
	mode, hash string // both empty when the file is gone
	staged     bool   // the index differs from the last commit
	added      bool   // git has never had it
	lines      int    // of an added file
}

// changed are the files that are not committed, by path from the top folder. write also puts
// their content into the git store.
func (k keeper) changed(ctx context.Context, write bool) (map[string]diskFile, error) {
	out, err := k.git.output(ctx, "", "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	files := map[string]diskFile{}
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) < 4 {
			continue
		}
		state, path := entry[:2], entry[3:]
		if strings.Contains(state, "U") || state == "AA" || state == "DD" {
			return nil, fmt.Errorf("%s has a merge conflict: finish or abort the merge first", path)
		}
		files[path] = diskFile{staged: state[0] != ' ' && state[0] != '?', added: state == "??" || state[0] == 'A'}
	}
	// Files that git was told not to look at do not show in its status.
	flags, err := k.git.output(ctx, "", "ls-files", "-v", "-z")
	if err != nil {
		return nil, err
	}
	for entry := range strings.SplitSeq(flags, "\x00") {
		if len(entry) < 3 || entry[0] != 'S' && (entry[0] < 'a' || entry[0] > 'z') {
			continue
		}
		if _, known := files[entry[2:]]; known {
			continue
		}
		if _, err := os.Lstat(filepath.Join(k.path, entry[2:])); err == nil {
			files[entry[2:]] = diskFile{}
		}
	}
	for path, f := range files {
		if err := k.read(ctx, path, &f, write); err != nil {
			return nil, err
		}
		files[path] = f
	}
	return files, nil
}

func (k keeper) read(ctx context.Context, path string, f *diskFile, write bool) error {
	full := filepath.Join(k.path, path)
	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	args := []string{"hash-object", "--no-filters"} // to the byte, whatever git would do to it
	if write {
		args = append(args, "-w")
	}
	stdin := ""
	switch {
	case info.Mode().IsRegular():
		f.mode = "100644"
		if info.Mode()&0o100 != 0 {
			f.mode = "100755"
		}
		args = append(args, "--", full)
	case info.Mode()&os.ModeSymlink != 0:
		f.mode = "120000"
		if stdin, err = os.Readlink(full); err != nil {
			return err
		}
		args = append(args, "--stdin")
	case info.IsDir():
		return fmt.Errorf("%s is a git repo of its own with changes: take it out of the worktree first", path)
	default:
		return fmt.Errorf("%s is not a file that git can keep", path)
	}
	out, err := k.git.output(ctx, stdin, args...)
	if err != nil {
		return err
	}
	f.hash = strings.TrimSpace(out)
	if f.added && !write && f.mode != "120000" {
		data, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		if !bytes.Contains(data[:min(len(data), 8000)], []byte{0}) {
			f.lines = bytes.Count(data, []byte("\n"))
			if len(data) > 0 && data[len(data)-1] != '\n' {
				f.lines++
			}
		}
	}
	return nil
}

// commit makes a commit of the worktree as it is on disk. When something was staged, its second
// parent is the state of the index, as git stash does it.
func (k keeper) commit(ctx context.Context, files map[string]diskFile, head string) (string, error) {
	tmp, err := os.MkdirTemp("", "bright-keep-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	index, err := k.git.output(ctx, "", "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	// The work is done in a copy of the index. The real one is not touched.
	data, err := os.ReadFile(strings.TrimSuffix(index, "\n"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	copied := filepath.Join(tmp, "index")
	if err == nil {
		if err := os.WriteFile(copied, data, 0o600); err != nil {
			return "", err
		}
	}
	g := k.git.with("GIT_INDEX_FILE="+copied,
		"GIT_AUTHOR_NAME=Bright", "GIT_AUTHOR_EMAIL=bright@localhost", "GIT_COMMITTER_NAME=Bright", "GIT_COMMITTER_EMAIL=bright@localhost")

	var parents []string
	if head != "" {
		parents = append(parents, "-p", head)
	}
	save := func(message string, parents []string) (string, error) {
		tree, err := g.output(ctx, "", "write-tree")
		if err != nil {
			return "", err
		}
		out, err := g.output(ctx, message, append([]string{"commit-tree", strings.TrimSpace(tree)}, parents...)...)
		return strings.TrimSpace(out), err
	}
	for _, f := range files {
		if f.staged {
			staged, err := save("What was staged in "+k.path+"\n", parents)
			if err != nil {
				return "", err
			}
			parents = append(parents, "-p", staged)
			break
		}
	}
	none := strings.Repeat("0", max(40, len(head))) // longer in a repo with SHA-256
	var gone, there strings.Builder
	for path, f := range files {
		if f.mode == "" {
			fmt.Fprintf(&gone, "0 %s\t%s\x00", none, path)
		} else {
			fmt.Fprintf(&there, "%s %s\t%s\x00", f.mode, f.hash, path)
		}
	}
	// What is gone goes first: a folder can have taken the place of a file.
	if _, err := g.output(ctx, gone.String()+there.String(), "update-index", "--add", "--replace", "-z", "--index-info"); err != nil {
		return "", err
	}
	return save("Files that were not committed in "+k.path+"\n\nKept by Bright before the worktree was removed.\n", parents)
}

// write makes all refs, or none.
func (k keeper) write(ctx context.Context, refs map[string]string) error {
	var in strings.Builder
	in.WriteString("start\n")
	for ref, commit := range refs {
		fmt.Fprintf(&in, "create %s %s\n", ref, commit)
	}
	in.WriteString("prepare\ncommit\n")
	_, err := k.git.output(ctx, in.String(), "update-ref", "--stdin")
	return err
}

// check reads the copy back, and compares it with what is on disk now.
func (k keeper) check(ctx context.Context, refs map[string]string, files map[string]diskFile, before tips) error {
	for ref, commit := range refs {
		if got := k.commitOf(ctx, ref); got == "" || got != commit {
			return fmt.Errorf("the copy %s cannot be read back", ref)
		}
	}
	for ref, commit := range refs {
		if !strings.HasSuffix(ref, "/files") {
			continue
		}
		out, err := k.git.output(ctx, "", "ls-tree", "-r", "-z", commit)
		if err != nil {
			return err
		}
		in := map[string]string{}
		for entry := range strings.SplitSeq(out, "\x00") {
			if meta, path, ok := strings.Cut(entry, "\t"); ok {
				in[path] = meta
			}
		}
		var blobs strings.Builder
		for path, f := range files {
			want := ""
			if f.mode != "" {
				want = f.mode + " blob " + f.hash
				blobs.WriteString(f.hash + "\n")
			}
			if in[path] != want {
				return fmt.Errorf("the copy of %s is not right", path)
			}
		}
		found, err := k.git.output(ctx, blobs.String(), "cat-file", "--batch-check")
		if err != nil {
			return err
		}
		if strings.Contains(found, " missing") {
			return errors.New("a file is missing from the copy")
		}
	}
	now, err := k.changed(ctx, false)
	if err != nil {
		return err
	}
	same := len(now) == len(files)
	for path, f := range now {
		old, ok := files[path]
		same = same && ok && old.mode == f.mode && old.hash == f.hash && old.staged == f.staged
	}
	after, err := k.tips(ctx)
	if err != nil {
		return err
	}
	if !same || after != before {
		return errors.New("something in the worktree changed while the copy was made: is an agent at work there?")
	}
	return nil
}

var notInRef = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func refName(name string) string {
	if name = strings.Trim(notInRef.ReplaceAllString(name, "-"), "-"); name == "" {
		return "worktree"
	}
	return name
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
