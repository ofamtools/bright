package gittrack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// emptyTree is git's name for a folder without files. The first commit is compared with it.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// twoTrees are the two sides that git compares.
type twoTrees struct {
	g    gitDir
	args []string // one tree for the files on the disk, else two
	disk bool     // the newer side is a worktree with what is not saved in it
}

// treesOf works out the two sides of a source. A commit is compared with its first parent. Two
// points are compared from where they parted: what the second one changed since then.
func treesOf(ctx context.Context, from domain.FileSource) (twoTrees, error) {
	t := twoTrees{g: newGitDir(from.Dir, "GIT_LITERAL_PATHSPECS=1")}
	if from.Kind == domain.FilesCommit {
		hash, err := t.g.commit(ctx, from.ID)
		if err != nil {
			return t, err
		}
		parent, err := t.g.commit(ctx, hash+"^1")
		if err != nil {
			parent = emptyTree
		}
		t.args = []string{parent, hash}
		return t, nil
	}
	to := cmp.Or(from.To, "HEAD")
	if filepath.IsAbs(to) {
		here, err1 := commonDir(ctx, from.Dir)
		there, err2 := commonDir(ctx, to)
		if err := errors.Join(err1, err2); err != nil {
			return t, err
		}
		if here != there {
			return t, fmt.Errorf("%s is a worktree of another repo", domain.ShortCwd(to))
		}
		t.g, t.disk, to = newGitDir(to, "GIT_LITERAL_PATHSPECS=1"), true, "HEAD"
	}
	hash, err := t.g.commit(ctx, to)
	if err != nil {
		return t, err
	}
	base := emptyTree // no first point: from the beginning
	if from.ID != "" {
		first, err := t.g.commit(ctx, from.ID)
		if err != nil {
			return t, err
		}
		if out, err := t.g.run(ctx, "merge-base", first, hash); err == nil && out != "" {
			base = out
		}
	}
	if t.args = []string{base}; !t.disk {
		t.args = append(t.args, hash)
	}
	return t, nil
}

// commit is the full hash of what somebody typed.
func (g gitDir) commit(ctx context.Context, name string) (string, error) {
	hash, err := g.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("there is no commit %s", name)
	}
	return hash, nil
}

func (t twoTrees) diffArgs(more ...string) []string {
	return slices.Concat([]string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--ignore-submodules", "-M"}, more, t.args, []string{"--"})
}

// files are all files that differ.
func (t twoTrees) files(ctx context.Context) (files []domain.ChangedFile, cut bool, err error) {
	raw, cut, err := t.g.read(ctx, listBytesRead, t.diffArgs("--raw", "--numstat", "-z")...)
	if err != nil {
		return nil, false, err
	}
	files = parseRange(string(raw))
	if !t.disk {
		return files, cut, nil
	}
	all, _, more, err := t.g.status(ctx)
	if err != nil {
		return nil, false, err
	}
	fresh := slices.DeleteFunc(all, func(f domain.ChangedFile) bool {
		return f.Letter != domain.LetterNew || strings.HasSuffix(f.Path, "/")
	})
	t.g.measure(ctx, fresh[:min(len(fresh), filesRead)], true)
	return append(files, fresh...), cut || more, nil
}

// listRange lists the files of a commit, or between two points.
func listRange(ctx context.Context, from domain.FileSource) (domain.FileList, error) {
	t, err := treesOf(ctx, from)
	if err != nil {
		return domain.FileList{}, err
	}
	files, cut, err := t.files(ctx)
	if err != nil {
		return domain.FileList{}, err
	}
	var leftOut []string
	if cut {
		leftOut = append(leftOut, "there are more changed files than Mabuchii counts")
	}
	count := len(files)
	if more := count - filesRead; more > 0 {
		files = files[:filesRead]
		leftOut = append(leftOut, strconv.Itoa(more)+" more files are counted, but not listed")
	}
	return domain.NewFileList(from, files, count, leftOut), nil
}

// parseRange reads git's --raw and --numstat with -z: first all files with their letter, then all
// again, in the same order, with their lines.
func parseRange(raw string) []domain.ChangedFile {
	var files []domain.ChangedFile
	part := strings.Split(raw, "\x00")
	next := func() string {
		if len(part) == 0 {
			return ""
		}
		out := part[0]
		part = part[1:]
		return out
	}
	n := 0
	for len(part) > 0 {
		head := next()
		if strings.HasPrefix(head, ":") {
			f := domain.ChangedFile{Letter: domain.LetterModified, Path: next()}
			letter := head[strings.LastIndexByte(head, ' ')+1:]
			switch letter[:min(1, len(letter))] {
			case "A":
				f.Letter = domain.LetterAdded
			case "D":
				f.Letter = domain.LetterDeleted
			case "U":
				f.Letter = domain.LetterConflict
			case "R":
				f.Letter, f.OldPath, f.Path = domain.LetterRenamed, f.Path, next()
			}
			if f.Path != "" {
				files = append(files, f)
			}
			continue
		}
		lines := strings.SplitN(head, "\t", 3)
		if len(lines) < 3 || n >= len(files) {
			continue
		}
		if lines[2] == "" { // a renamed file has its two names after it
			next()
			next()
		}
		f := &files[n]
		n++
		if lines[0] == "-" {
			f.Uncounted = "binary"
			continue
		}
		f.Added, _ = strconv.Atoi(lines[0])
		f.Removed, _ = strconv.Atoi(lines[1])
	}
	for i := n; i < len(files); i++ {
		files[i].Uncounted = "not counted"
	}
	return files
}

// diffRange is what is different in one file of such a list.
func diffRange(ctx context.Context, from domain.FileSource, path string) (domain.FileDiff, error) {
	t, err := treesOf(ctx, from)
	if err != nil {
		return domain.FileDiff{Source: from, Path: path}, err
	}
	return t.diff(ctx, domain.FileDiff{Source: from, Path: path})
}

// diff compares one file. A renamed one is compared with the one that it was.
func (t twoTrees) diff(ctx context.Context, d domain.FileDiff) (domain.FileDiff, error) {
	files, _, err := t.files(ctx)
	if err != nil {
		return d, err
	}
	i := slices.IndexFunc(files, func(f domain.ChangedFile) bool { return f.Path == d.Path })
	if i < 0 {
		return d, fmt.Errorf("%s has not changed there", d.Path)
	}
	old := files[i].OldPath
	if d.Letter = files[i].Letter; d.Letter == domain.LetterNew {
		from := d.Source
		d.Source.Dir = t.g.folder()
		d, err = wholeFile(d)
		d.Source = from
		return d, err
	}
	paths := []string{d.Path}
	if old != "" {
		paths = append(paths, old)
	}
	out, cut, err := t.g.read(ctx, diffBytesRead, append(t.diffArgs("-U3"), paths...)...)
	if err != nil {
		return d, err
	}
	parseDiff(&d, string(out), cut)
	switch {
	case old != "" && len(d.Parts) == 0:
		d.Note = "Only its name changed. It was " + old
	case old != "":
		d.Note = strings.TrimPrefix(d.Note+". It was "+old, ". ")
	}
	return d, nil
}

// DiffAll reads all that is different in a list as one text, such as the whole of a commit. The
// name of a file stands before each of its places.
func DiffAll(ctx context.Context, from domain.FileSource) (domain.FileDiff, error) {
	all := domain.FileDiff{Source: from}
	if from.Kind != domain.FilesCommit && from.Kind != domain.FilesCompare {
		return all, fmt.Errorf("Mabuchii cannot show all of %s at once", from.Name())
	}
	ctx, cancel := context.WithTimeout(ctx, dirtyTimeout)
	defer cancel()
	t, err := treesOf(ctx, from)
	if err != nil {
		return all, err
	}
	return t.all(ctx, all)
}

func (t twoTrees) all(ctx context.Context, all domain.FileDiff) (domain.FileDiff, error) {
	out, cut, err := t.g.read(ctx, diffBytesRead, append([]string{"-c", "core.quotePath=false"}, t.diffArgs("-U3")...)...)
	if err != nil {
		return all, err
	}
	for part := range strings.SplitSeq("\n"+string(out), "\ndiff --git ") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		one := domain.FileDiff{}
		parseDiff(&one, "diff --git "+part, false)
		name := diffName(part)
		if len(one.Parts) == 0 {
			one.Parts = []domain.DiffPart{{Title: one.Note}}
		}
		for i := range one.Parts {
			one.Parts[i].Title = strings.TrimSuffix(name+" · "+one.Parts[i].Title, " · ")
		}
		all.Parts, all.Added, all.Removed = append(all.Parts, one.Parts...), all.Added+one.Added, all.Removed+one.Removed
		if cut = cut || all.Added+all.Removed > diffLinesRead; cut {
			break
		}
	}
	switch {
	case cut:
		all.Note = "The diff is long: only its first part is shown"
	case len(all.Parts) == 0:
		all.Note = "No line is different"
	}
	if t.disk {
		all.Note = strings.TrimPrefix(all.Note+". New files are only in the list of files", ". ")
	}
	return all, nil
}

// diffName is the file that a part of git's answer is about.
func diffName(part string) string {
	old := ""
	for line := range strings.SplitSeq(part, "\n") {
		if name, ok := strings.CutPrefix(line, "+++ b/"); ok {
			return name
		}
		if name, ok := strings.CutPrefix(line, "rename to "); ok {
			return name
		}
		if name, ok := strings.CutPrefix(line, "--- a/"); ok {
			old = name // of a deleted file there is no other name
		}
		if strings.HasPrefix(line, "@@ ") {
			break
		}
	}
	if old == "" { // a file without lines, such as a picture
		names, _, _ := strings.Cut(part, "\n")
		if _, name, ok := strings.Cut(names, " b/"); ok {
			return name
		}
	}
	return old
}
