package gittrack

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

// What reading one worktree may cost. More than that is counted, and said, but not read.
const (
	filesRead       = 300
	newBytesRead    = 16 << 20 // of all new files, to count their lines
	newFileRead     = 2 << 20  // of one
	listBytesRead   = 8 << 20
	commitsRead     = 50
	asideRead       = 10
	unsavedTimeout  = 6 * time.Second
	headLogTailRead = 64 << 10
)

// Unsaved is what git says about one worktree.
type Unsaved struct {
	list     domain.FileList
	commits  []domain.SavedCommit
	commitsN int
	noRemote bool
	gitMoved map[int64]bool // the seconds in which git itself moved this worktree
}

// List is the changed files.
func (u Unsaved) List() domain.FileList { return u.list }

// Commits are the newest commits that no remote has, and how many there are.
func (u Unsaved) Commits() ([]domain.SavedCommit, int) { return u.commits, u.commitsN }

// NoRemote reports whether the repo has no other place to send commits to.
func (u Unsaved) NoRemote() bool { return u.noRemote }

// GitWrote reports whether a checkout, a merge or another git command ran in that second. Such a
// command sets the time of files, so the time says nothing about who changed them.
func (u Unsaved) GitWrote(at time.Time) bool {
	return u.gitMoved[at.Unix()] || u.gitMoved[at.Unix()-1]
}

// ReadUnsaved asks git what is not committed in a worktree, and which commits no remote has. It
// writes nothing and takes no lock. base is the default branch: a repo without a remote has only
// that to compare a worktree with.
func ReadUnsaved(ctx context.Context, from domain.FileSource, base string, main bool) (Unsaved, error) {
	ctx, cancel := context.WithTimeout(ctx, unsavedTimeout)
	defer cancel()
	list, noCommit, err := listUnsaved(ctx, from)
	if err != nil {
		return Unsaved{}, err
	}
	u := Unsaved{list: list, gitMoved: gitTimes(from.Dir)}
	if noCommit {
		return u, nil
	}
	return u, u.readCommits(ctx, newGitDir(from.Dir), base, main)
}

func listUnsaved(ctx context.Context, from domain.FileSource) (list domain.FileList, noCommit bool, err error) {
	if fi, err := os.Stat(from.Dir); err != nil || !fi.IsDir() {
		return list, false, errors.New("the folder is not there")
	}
	g := newGitDir(from.Dir)
	files, noCommit, cut, err := g.status(ctx)
	if err != nil {
		return list, false, err
	}
	var leftOut []string
	if cut {
		leftOut = append(leftOut, "there are more changed files than Bright counts")
	}
	kept := files[:0]
	own := 0
	for _, f := range files {
		if strings.HasSuffix(f.Path, "/") { // a folder with a git repo of its own
			own++
			continue
		}
		kept = append(kept, f)
	}
	if own == 1 {
		leftOut = append(leftOut, "1 folder is a git repo of its own and is not listed")
	} else if own > 1 {
		leftOut = append(leftOut, strconv.Itoa(own)+" folders are git repos of their own and are not listed")
	}
	count := len(kept)
	if more := count - filesRead; more > 0 {
		kept = kept[:filesRead]
		leftOut = append(leftOut, strconv.Itoa(more)+" more files are counted, but not listed")
	}
	g.measure(ctx, kept, noCommit)
	return domain.NewFileList(from, kept, count, leftOut), noCommit, nil
}

// status lists the changed files. With paths only those.
func (g gitDir) status(ctx context.Context, paths ...string) (files []domain.ChangedFile, noCommit, cut bool, err error) {
	args := []string{"status", "--porcelain=v2", "-z", "--branch", "--no-renames", "--ignore-submodules", "--untracked-files=all", "--"}
	raw, cut, err := g.read(ctx, listBytesRead, append(args, paths...)...)
	if err != nil {
		return nil, false, false, err
	}
	files, noCommit = parseStatus(raw)
	return files, noCommit, cut, nil
}

// parseStatus reads git's second status format. noCommit is true in a repo without a commit.
func parseStatus(raw []byte) (files []domain.ChangedFile, noCommit bool) {
	at := map[string]int{}
	end := bytes.LastIndexByte(raw, 0) // what follows was cut off
	for line := range strings.SplitSeq(string(raw[:end+1]), "\x00") {
		f := domain.ChangedFile{}
		switch {
		case line == "# branch.oid (initial)":
			noCommit = true
			continue
		case strings.HasPrefix(line, "? "):
			f.Path, f.Letter = line[2:], domain.LetterNew
			if i, ok := at[f.Path]; ok { // taken out of git, but still on the disk
				files[i].Letter = domain.LetterModified
				continue
			}
		case strings.HasPrefix(line, "1 "):
			part := strings.SplitN(line, " ", 9)
			if len(part) < 9 || len(part[1]) < 2 {
				continue
			}
			f.Path, f.Letter = part[8], domain.LetterModified
			index, disk := part[1][0], part[1][1]
			switch {
			case disk == 'D' || index == 'D' && disk == '.':
				f.Letter = domain.LetterDeleted
			case index == 'A' || disk == 'A':
				f.Letter = domain.LetterAdded
			}
			switch {
			case index != '.' && disk == '.':
				f.Staged = domain.AllStaged
			case index != '.':
				f.Staged = domain.PartStaged
			}
		case strings.HasPrefix(line, "u "):
			part := strings.SplitN(line, " ", 11)
			if len(part) < 11 {
				continue
			}
			f.Path, f.Letter = part[10], domain.LetterConflict
		default:
			continue
		}
		at[f.Path] = len(files)
		files = append(files, f)
	}
	return files, noCommit
}

// measure adds the size, the time and the lines of the files, as far as the limits go.
func (g gitDir) measure(ctx context.Context, files []domain.ChangedFile, noCommit bool) {
	inGit := false
	for _, f := range files {
		inGit = inGit || !f.IsNew()
	}
	var lines map[string][2]string
	if inGit && !noCommit {
		lines = g.numstat(ctx, "HEAD")
	}
	room := int64(newBytesRead)
	for i := range files {
		f := &files[i]
		path := filepath.Join(g.path, f.Path)
		info, err := os.Lstat(path)
		if err == nil {
			f.ChangedAt, f.Size = info.ModTime(), info.Size()
		}
		n, counted := lines[f.Path]
		switch {
		case f.IsNew() && err != nil:
			f.Uncounted = "cannot be read"
		case f.IsNew() && !info.Mode().IsRegular():
			f.Uncounted = "no plain file"
		case f.IsNew() && (f.Size > newFileRead || f.Size > room):
			f.Uncounted = "large"
		case f.IsNew():
			room -= f.Size
			f.Added, f.Uncounted = countLines(path)
		case counted && n[0] == "-":
			f.Uncounted = "binary"
		case counted:
			f.Added, _ = strconv.Atoi(n[0])
			f.Removed, _ = strconv.Atoi(n[1])
		case lines == nil:
			f.Uncounted = "not counted"
		}
	}
}

// numstat is how many lines each changed file won and lost since a commit, or nil when git
// cannot say.
func (g gitDir) numstat(ctx context.Context, since string) map[string][2]string {
	raw, _, err := g.read(ctx, listBytesRead, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules", since, "--")
	if err != nil {
		return nil
	}
	out := map[string][2]string{}
	for line := range strings.SplitSeq(string(raw), "\x00") {
		if part := strings.SplitN(line, "\t", 3); len(part) == 3 {
			out[part[2]] = [2]string{part[0], part[1]}
		}
	}
	return out
}

func countLines(path string) (n int, uncounted string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, "cannot be read"
	}
	if isBinary(data) {
		return 0, "binary"
	}
	n = bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n, ""
}

func isBinary(data []byte) bool { return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 }

// readCommits finds the commits of this worktree that no remote has.
func (u *Unsaved) readCommits(ctx context.Context, g gitDir, base string, main bool) error {
	remotes, err := g.run(ctx, "remote")
	if err != nil {
		return plainError(ctx, err)
	}
	u.noRemote = remotes == ""
	not := []string{"--not", "--remotes"}
	if u.noRemote {
		if not = nil; !main && g.ok(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+base+"^{commit}") {
			not = []string{"--not", "refs/heads/" + base}
		}
	}
	if u.commits, err = listCommits(ctx, g, commitsRead, not...); err != nil {
		return plainError(ctx, err)
	}
	if u.commitsN = len(u.commits); u.commitsN == commitsRead {
		if n, err := countCommits(ctx, g, append([]string{"HEAD"}, not...)...); err == nil {
			u.commitsN = n
		}
	}
	return nil
}

func listCommits(ctx context.Context, g gitDir, limit int, not ...string) ([]domain.SavedCommit, error) {
	out, err := g.run(ctx, append([]string{"log", "--no-show-signature", "--format=%h%x1f%ct%x1f%s", "-n", strconv.Itoa(limit), "HEAD"}, not...)...)
	if err != nil {
		return nil, err
	}
	var list []domain.SavedCommit
	for line := range strings.SplitSeq(out, "\n") {
		if hash, at, subject, ok := threeParts(line); ok {
			list = append(list, domain.SavedCommit{Hash: hash, At: at, Subject: subject})
		}
	}
	return list, nil
}

func threeParts(line string) (id string, at time.Time, text string, ok bool) {
	part := strings.SplitN(line, "\x1f", 3)
	if len(part) < 3 {
		return "", at, "", false
	}
	return part[0], unixTime(part[1]), part[2], true
}

func unixTime(text string) time.Time {
	sec, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// UnmergedCommits are the newest commits of a worktree that the default branch does not have.
func UnmergedCommits(ctx context.Context, worktree, base string) ([]domain.SavedCommit, error) {
	g := newGitDir(worktree)
	not := []string{"--not"}
	for _, name := range []string{"refs/heads/" + base, "refs/remotes/origin/" + base} {
		if base != "" && g.ok(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}") {
			not = append(not, name)
		}
	}
	if len(not) == 1 {
		return nil, nil
	}
	return listCommits(ctx, g, commitsRead, not...)
}

// SetAside lists what git keeps out of sight in a repo (git: stash). All its worktrees share it.
func SetAside(ctx context.Context, repo string) ([]domain.SetAside, error) {
	g := newGitDir(repo)
	out, err := g.run(ctx, "stash", "list", "-n", strconv.Itoa(asideRead), "--format=%H%x1f%ct%x1f%gs")
	if err != nil {
		return nil, err
	}
	var list []domain.SetAside
	for line := range strings.SplitSeq(out, "\n") {
		hash, at, title, ok := threeParts(line)
		if !ok {
			continue
		}
		s := domain.SetAside{Title: title, ByGit: strings.Contains(title, "autostash"), At: at}
		if files, err := g.run(ctx, "diff", "--name-only", "--no-renames", hash+"^1", hash); err == nil && files != "" {
			s.Files = strings.Count(files, "\n") + 1
		}
		list = append(list, s)
	}
	return list, nil
}

// gitTimes reads the end of the worktree's own log of HEAD: when git switched, committed or
// merged there.
func gitTimes(worktree string) map[int64]bool {
	dir := filepath.Join(worktree, ".git")
	if text, err := os.ReadFile(dir); err == nil { // a worktree has a file that names the folder
		to, ok := strings.CutPrefix(strings.TrimSpace(string(text)), "gitdir: ")
		if !ok {
			return nil
		}
		if dir = to; !filepath.IsAbs(dir) {
			dir = filepath.Join(worktree, dir)
		}
	}
	file, err := os.Open(filepath.Join(dir, "logs", "HEAD"))
	if err != nil {
		return nil
	}
	defer file.Close()
	if size, err := file.Seek(0, io.SeekEnd); err == nil {
		_, _ = file.Seek(max(0, size-headLogTailRead), io.SeekStart)
	}
	data, _ := io.ReadAll(file)
	out := map[int64]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		who, _, _ := strings.Cut(line, "\t")
		if _, after, ok := strings.Cut(who, "> "); ok {
			sec, _, _ := strings.Cut(after, " ")
			if at := unixTime(sec); !at.IsZero() {
				out[at.Unix()] = true
			}
		}
	}
	return out
}
