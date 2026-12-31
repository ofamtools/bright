package gittrack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ofamtools/o-gitkit"
)

// KeptRefs is where copies are kept in the git store of a repo. They are no branches, and a
// normal push does not send them. Nothing removes them yet.
const KeptRefs = "refs/mabuchii/kept/"

const keepTimeout = 5 * time.Minute // for one git command; a large file takes long to pack

// Unsaved is what is lost when a worktree and its branch are removed by force.
type Unsaved struct {
	Files, Added, Removed int
	Commits               int      // that are not in the branch they were to be merged into
	Ignored               int      // files and folders that git ignores: they are never kept
	Empty                 int      // folders with nothing in them, which git cannot keep
	Repos                 []string // git repos of their own in folders that git ignores: not kept either
}

// Any reports whether there is something to keep.
func (u Unsaved) Any() bool { return u.Files > 0 || u.Commits > 0 }

// Kept says where a copy is.
type Kept struct {
	What    Unsaved
	Ref     string            // the start of the names of its refs
	Refs    map[string]string // their commits, by full name
	Restore []string          // the git commands that bring everything back
	Notes   []string          // what else to know
}

// WhatIsUnsaved reads what a forced removal of the worktree and the branch would lose. An error
// is the reason why it would be refused.
func WhatIsUnsaved(ctx context.Context, worktree, branch, base string) (Unsaved, error) {
	k, err := openKeeper(ctx, worktree, branch, base)
	if err != nil {
		return Unsaved{}, err
	}
	r, err := k.read(ctx)
	return r.what, err
}

// UnmergedCommits is how many commits of a branch are not in base. It is 0 without the branch.
func UnmergedCommits(ctx context.Context, repo, branch, base string) int {
	out, err := newGitDir(repo).run(ctx, "rev-list", "--count", "refs/heads/"+branch, "--not", base)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(out)
	return n
}

// reading is all that can be lost with a worktree, at one moment.
type reading struct {
	disk   snapshot
	files  map[string]diskFile // that are not committed
	staged string              // the index, as git lists it
	tips   tips
	what   Unsaved
}

func (k keeper) read(ctx context.Context) (reading, error) {
	var r reading
	if err := k.settled(); err != nil {
		return r, err
	}
	// The folder is looked at first. What changes while git reads it shows in the next look.
	var err error
	if r.disk, err = k.look(ctx, true); err != nil {
		return r, err
	}
	if r.staged, err = k.git.output(ctx, "", "ls-files", "-s", "-z"); err != nil {
		return r, err
	}
	index := parseIndex(r.staged)
	if err := k.noSubmodules(index); err != nil {
		return r, err
	}
	if r.files, err = k.changed(ctx, index); err != nil {
		return r, err
	}
	if err := k.allKnown(r.disk, index, r.files); err != nil {
		return r, err
	}
	if r.tips, err = k.tips(ctx); err != nil {
		return r, err
	}
	r.what, err = k.count(ctx, r)
	return r, err
}

func (k keeper) keep(ctx context.Context, r reading, name string) (Kept, error) {
	kept := Kept{What: r.what}
	if len(r.what.Repos) > 0 {
		kept.Notes = append(kept.Notes, "git repos of their own in ignored folders go too, and no copy has their commits: "+some(r.what.Repos))
	}
	if !r.what.Any() {
		return kept, nil
	}
	kept.Ref = KeptRefs + refName(name) + "-" + time.Now().UTC().Format("20060102-150405.000")
	refs := map[string]string{}
	if len(r.files) > 0 {
		if err := k.hash(ctx, r.files, true); err != nil {
			return Kept{}, err
		}
		commit, err := k.commit(ctx, r.files, r.tips.head)
		if err != nil {
			return Kept{}, err
		}
		refs[kept.Ref+"/files"] = commit
	}
	if r.tips.branchOpen {
		refs[kept.Ref+"/branch"] = r.tips.branch
	}
	if r.tips.headOpen {
		refs[kept.Ref+"/head"] = r.tips.head
	}
	if err := k.write(ctx, refs); err != nil {
		return Kept{}, err
	}
	if err := k.check(ctx, refs, r.files); err != nil {
		return Kept{}, fmt.Errorf("%w; what was copied is under %s", err, kept.Ref)
	}
	kept.Refs, kept.Restore = refs, k.restore(ctx, kept.Ref, refs)
	kept.Notes = append(kept.Notes, k.notes(ctx, kept.Ref, r)...)
	return kept, nil
}

// restore are the commands that undo the removal of the worktree and its branch.
func (k keeper) restore(ctx context.Context, start string, refs map[string]string) []string {
	git, folder := "git -C "+shellWord(k.repo), freeName(k.home+"-kept", func(name string) bool {
		_, err := os.Lstat(name)
		return err != nil
	})
	var out []string
	if ref := start + "/files"; refs[ref] != "" {
		out = append(out, fmt.Sprintf("%s worktree add --detach %s %s", git, shellWord(folder), ref))
	}
	if ref := start + "/branch"; refs[ref] != "" {
		out = append(out, fmt.Sprintf("%s branch %s %s", git, shellWord(k.branch), ref))
	}
	if ref := start + "/head"; refs[ref] != "" {
		branch := freeName(refName(filepath.Base(k.home))+"-kept", func(name string) bool {
			return k.commitOf(ctx, k.git, "refs/heads/"+name) == ""
		})
		out = append(out, fmt.Sprintf("%s branch %s %s", git, branch, ref))
	}
	return out
}

func freeName(name string, free func(string) bool) string {
	try := name
	for i := 2; !free(try) && i < 100; i++ {
		try = fmt.Sprintf("%s-%d", name, i)
	}
	return try
}

// notes say what the commands of restore do not bring back by themselves.
func (k keeper) notes(ctx context.Context, start string, r reading) []string {
	var out []string
	git := "git -C " + shellWord(k.repo)
	for _, f := range r.files {
		if f.staged {
			parent := "^2"
			if r.tips.head == "" {
				parent = "^1"
			}
			out = append(out, fmt.Sprintf("what was staged is in %s/files%s: %s show %s/files%s:FILE", start, parent, git, start, parent))
			break
		}
	}
	if altered := k.alteredByCheckout(ctx, r.files); len(altered) > 0 {
		out = append(out, fmt.Sprintf("git changes %s when it checks it out (line endings, a filter or ident); the exact bytes: %s show %s", some(altered), git, shellWord(start+"/files:"+altered[0])))
	}
	if mode, _ := k.git.run(ctx, "config", "--type=bool", "core.fileMode"); mode == "false" {
		out = append(out, "this repo does not follow which files are programs (core.fileMode), so such a change alone is not kept")
	}
	return out
}

// alteredByCheckout names the files that git does not write to disk as it has them.
func (k keeper) alteredByCheckout(ctx context.Context, files map[string]diskFile) []string {
	var in strings.Builder
	for path, f := range files {
		if !f.gone && f.mode != "120000" {
			in.WriteString(path + "\x00")
		}
	}
	out, err := k.git.output(ctx, in.String(), "check-attr", "-z", "--stdin", "text", "eol", "ident", "filter", "working-tree-encoding")
	if err != nil {
		return nil
	}
	crlf, _ := k.git.run(ctx, "config", "core.autocrlf")
	eol, _ := k.git.run(ctx, "config", "core.eol")
	crlfHere := strings.EqualFold(crlf, "true") || strings.EqualFold(eol, "crlf")
	altered, text := map[string]bool{}, map[string]string{}
	cells := strings.Split(out, "\x00")
	for i := 0; i+2 < len(cells); i += 3 {
		path, name, value := cells[i], cells[i+1], cells[i+2]
		none := value == "unspecified" || value == "unset"
		switch name {
		case "text":
			text[path] = value
		case "eol":
			altered[path] = altered[path] || value == "crlf" || value != "lf" && crlfHere && text[path] != "unset" && (text[path] != "unspecified" || strings.EqualFold(crlf, "true"))
		default:
			altered[path] = altered[path] || !none
		}
	}
	maps.DeleteFunc(altered, func(_ string, yes bool) bool { return !yes })
	return slices.Sorted(maps.Keys(altered))
}

// keeper reads one worktree and writes only into the git store.
type keeper struct {
	git          gitDir
	path         string // where the worktree is now
	home         string // where it belongs
	admin        string // what git knows of this worktree alone
	repo         string // the main checkout, or the store of a bare repo
	branch, base string
}

func openKeeper(ctx context.Context, worktree, branch, base string) (keeper, error) {
	out, err := newGitDir(worktree).output(ctx, "", "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	if err != nil {
		return keeper{}, err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 {
		return keeper{}, fmt.Errorf("the name of %s or its repo has a line break in it", worktree)
	}
	path, admin, repo := lines[0], lines[1], lines[2]
	if !sameFolder(path, worktree) { // the names can differ in upper and lower case, or in accents
		return keeper{}, fmt.Errorf("%s is not a worktree of its own, but a folder in %s", worktree, path)
	}
	if canonical(admin) == canonical(repo) {
		return keeper{}, fmt.Errorf("%s is the main checkout of its repo, and cannot be removed", path)
	}
	if filepath.Base(repo) == ".git" {
		repo = filepath.Dir(repo)
	}
	// Git wants the name that it knows the folder by.
	if raw, err := os.ReadFile(filepath.Join(admin, "gitdir")); err == nil {
		known := filepath.Dir(strings.TrimSpace(string(raw)))
		if !filepath.IsAbs(known) {
			known = filepath.Join(admin, known)
		}
		if sameFolder(known, path) {
			path = known
		}
	}
	return keeper{git: newGitDir(path), path: path, home: path, admin: admin, repo: repo, branch: branch, base: base}, nil
}

func sameFolder(a, b string) bool {
	one, err := os.Stat(a)
	if err != nil {
		return false
	}
	two, err := os.Stat(b)
	return err == nil && os.SameFile(one, two)
}

// settled refuses while git is in the middle of something: what it needs to go on is lost with
// the worktree. It also refuses what would stop a removal later on, after the copy.
func (k keeper) settled() error {
	if reason, locked := k.lock(); locked && !strings.HasPrefix(reason, lockReason) {
		return fmt.Errorf("%s is locked (%s). To unlock it: git -C %s worktree unlock %s", k.home, cmp.Or(reason, "no reason given"), shellWord(k.repo), shellWord(k.home))
	}
	if _, err := os.Lstat(k.home + AsideSuffix); err == nil {
		return fmt.Errorf("%s is in the way: look at what is in it, and move it", k.home+AsideSuffix)
	}
	for name, what := range map[string]string{
		"rebase-merge": "a rebase", "rebase-apply": "a rebase", "MERGE_HEAD": "a merge", "CHERRY_PICK_HEAD": "a cherry-pick", "REVERT_HEAD": "a revert",
	} {
		if _, err := os.Lstat(filepath.Join(k.admin, name)); err == nil {
			return fmt.Errorf("%s is not finished in %s: finish or abort it first", what, k.path)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(k.admin, "modules")); len(entries) > 0 {
		return fmt.Errorf("%s has a submodule with a git store of its own, and commits in it would be lost: push them, then run git submodule deinit and delete %s", k.path, filepath.Join(k.admin, "modules"))
	}
	return nil
}

type indexEntry struct{ mode, hash string }

func parseIndex(text string) map[string]indexEntry {
	index := map[string]indexEntry{}
	for line := range strings.SplitSeq(text, "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 {
			index[path] = indexEntry{f[0], f[1]}
		}
	}
	return index
}

func (k keeper) noSubmodules(index map[string]indexEntry) error {
	for path, e := range index {
		if e.mode != "160000" {
			continue
		}
		if entries, _ := os.ReadDir(filepath.Join(k.path, path)); len(entries) > 0 {
			return fmt.Errorf("%s is a submodule and has files, which are not kept: take them out first", path)
		}
	}
	return nil
}

// allKnown makes sure that git spoke of every file there is.
func (k keeper) allKnown(disk snapshot, index map[string]indexEntry, files map[string]diskFile) error {
	if odd := disk.unknown(k.path, maps.Keys(index), maps.Keys(files)); len(odd) > 0 {
		return fmt.Errorf("git does not say what this is, so it would be lost: %s", some(odd))
	}
	return nil
}

// output is what a command prints, to the byte. stdin may be empty.
func (g gitDir) output(ctx context.Context, stdin string, args ...string) (string, error) {
	res, err := trackRunner.Exec(ctx, gitkit.Call{
		Dir:        g.path,
		GlobalArgs: g.globalOpts(),
		Args:       args,
		Env:        g.env,
		Stdin:      strings.NewReader(stdin),
		Timeout:    keepTimeout,
		Grace:      time.Second,
	})
	if err != nil {
		var gerr *gitkit.Error
		if errors.As(err, &gerr) {
			if text := strings.TrimSpace(string(gerr.Stderr)); text != "" {
				return "", fmt.Errorf("git %s: %s", args[0], text)
			}
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(res.Stdout), nil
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
	t := tips{head: k.commitOf(ctx, k.git, "HEAD")}
	if k.branch != "" && k.branch != k.base {
		t.branch = k.commitOf(ctx, k.git, "refs/heads/"+k.branch)
	}
	t.branchOpen = t.branch != "" && !k.merged(ctx, t.branch)
	if t.head != "" && t.head != t.branch && !k.git.ok(ctx, "symbolic-ref", "--quiet", "HEAD") {
		held, err := k.git.output(ctx, "", "for-each-ref", "--contains="+t.head, "--count=1", "refs/heads", "refs/remotes", "refs/tags")
		if err != nil {
			return t, err
		}
		// Held by the branch that goes too is enough: that is merged, or copied itself.
		t.headOpen = held == ""
	}
	return t, nil
}

func (k keeper) commitOf(ctx context.Context, git gitDir, name string) string {
	out, _ := git.run(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	return out
}

// merged reports whether base has a commit. When git cannot tell, it counts as not merged.
func (k keeper) merged(ctx context.Context, commit string) bool {
	return k.base != "" && k.git.ok(ctx, "merge-base", "--is-ancestor", commit, k.base)
}

func (k keeper) count(ctx context.Context, r reading) (Unsaved, error) {
	u := Unsaved{Files: len(r.files)}
	u.Ignored, u.Empty, u.Repos = r.disk.notKept()
	for path, f := range r.files {
		if f.added && !f.gone && r.disk.isFile(path) {
			n, err := countLines(filepath.Join(k.path, path))
			if err != nil {
				return u, err
			}
			u.Added += n
		}
	}
	if r.tips.head != "" && len(r.files) > 0 {
		stat, err := k.git.output(ctx, "", "diff", "--numstat", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules", "-z", r.tips.head, "--")
		if err != nil {
			return u, err
		}
		for line := range strings.SplitSeq(stat, "\x00") {
			cells := strings.SplitN(line, "\t", 3)
			if len(cells) < 3 || r.files[cells[2]].added {
				continue
			}
			plus, _ := strconv.Atoi(cells[0]) // "-" for a file that is not text
			minus, _ := strconv.Atoi(cells[1])
			u.Added, u.Removed = u.Added+plus, u.Removed+minus
		}
	}
	args := []string{"rev-list", "--count"}
	if r.tips.branchOpen {
		args = append(args, r.tips.branch)
	}
	if r.tips.headOpen {
		args = append(args, r.tips.head)
	}
	if len(args) == 2 {
		return u, nil
	}
	if base := k.commitOf(ctx, k.git, k.base); k.base != "" && base != "" {
		args = append(args, "--not", base)
	}
	n, err := k.git.run(ctx, args...)
	if err != nil {
		return u, err
	}
	u.Commits, err = strconv.Atoi(n)
	// A commit that base does not have is there, whatever the count says.
	u.Commits = max(1, u.Commits)
	return u, err
}

// diskFile is a file that is not committed, as it is on disk.
type diskFile struct {
	gone       bool
	mode, hash string // empty when it is gone, and before hash
	staged     bool   // the index differs from the last commit
	added      bool   // git has never had it
}

// changed are the files that are not committed, by path from the top folder.
func (k keeper) changed(ctx context.Context, index map[string]indexEntry) (map[string]diskFile, error) {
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
		switch {
		case strings.Contains(state, "U") || state == "AA" || state == "DD":
			return nil, fmt.Errorf("%s has a merge conflict: finish or abort the merge first", path)
		case strings.HasSuffix(path, "/"):
			return nil, fmt.Errorf("%s is a git repo of its own: take it out of the worktree first", path)
		}
		// A file that was taken out of the index and is still on disk has two entries.
		f, twice := files[path]
		f.gone = (state[1] == 'D' || state == "D ") && (!twice || f.gone)
		f.staged = f.staged || state[0] != ' ' && state[0] != '?'
		f.added = state == "??" && !twice || state[0] == 'A'
		files[path] = f
	}
	return files, k.unwatched(ctx, index, files)
}

// unwatched adds the files that git was told not to look at, when they are changed after all.
func (k keeper) unwatched(ctx context.Context, index map[string]indexEntry, files map[string]diskFile) error {
	flags, err := k.git.output(ctx, "", "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	var names []string
	var in strings.Builder
	for entry := range strings.SplitSeq(flags, "\x00") {
		if len(entry) < 3 || entry[0] != 'S' && (entry[0] < 'a' || entry[0] > 'z') {
			continue
		}
		path := entry[2:]
		if _, known := files[path]; known || !k.onDisk(path) {
			continue
		}
		info, err := os.Lstat(filepath.Join(k.path, path))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || index[path].mode == "120000" {
			files[path] = diskFile{}
			continue
		}
		names = append(names, path)
		in.WriteString(quoted(path) + "\n")
	}
	if len(names) == 0 {
		return nil
	}
	// With the filters of the repo: that is how git compares.
	out, err := k.git.output(ctx, in.String(), "hash-object", "--stdin-paths")
	if err != nil {
		return err
	}
	hashes := strings.Fields(out)
	if len(hashes) != len(names) {
		return errors.New("git did not read all files")
	}
	for i, path := range names {
		if hashes[i] != index[path].hash {
			files[path] = diskFile{}
		}
	}
	return nil
}

// onDisk is false for a path that leads through a link: that is a file of somewhere else.
func (k keeper) onDisk(path string) bool {
	info, err := os.Lstat(filepath.Join(k.path, path))
	if err != nil || info.IsDir() {
		return false
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		if info, err := os.Lstat(filepath.Join(k.path, dir)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// commit makes a commit of the worktree as it is on disk. When something was staged, its second
// parent is the state of the index, as git stash does it.
func (k keeper) commit(ctx context.Context, files map[string]diskFile, head string) (string, error) {
	tmp, err := os.MkdirTemp("", "mabuchii-keep-")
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
		"GIT_AUTHOR_NAME=Mabuchii", "GIT_AUTHOR_EMAIL=mabuchii@localhost", "GIT_COMMITTER_NAME=Mabuchii", "GIT_COMMITTER_EMAIL=mabuchii@localhost")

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
			staged, err := save("What was staged in "+k.home+"\n", parents)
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
		if f.gone {
			fmt.Fprintf(&gone, "0 %s\t%s\x00", none, path)
		} else {
			fmt.Fprintf(&there, "%s %s\t%s\x00", f.mode, f.hash, path)
		}
	}
	// What is gone goes first: a folder can have taken the place of a file.
	if _, err := g.output(ctx, gone.String()+there.String(), "update-index", "--add", "--replace", "-z", "--index-info"); err != nil {
		return "", err
	}
	return save("Files that were not committed in "+k.home+"\n\nKept by Mabuchii before the worktree was removed.\n", parents)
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

// check reads the copy back from the git store.
func (k keeper) check(ctx context.Context, refs map[string]string, files map[string]diskFile) error {
	for ref, commit := range refs {
		if got := k.commitOf(ctx, k.git, ref); got == "" || got != commit {
			return fmt.Errorf("the copy %s cannot be read back", ref)
		}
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
			if !f.gone {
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
