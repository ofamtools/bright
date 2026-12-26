package gittrack

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

const (
	diffBytesRead = 1 << 20
	diffLinesRead = 4000
	lineBytesRead = 2000
)

// fileReader reads the lists of one kind of source, and what is different in one of the files.
type fileReader struct {
	list func(ctx context.Context, from domain.FileSource) (domain.FileList, error)
	diff func(ctx context.Context, from domain.FileSource, path string) (domain.FileDiff, error)
}

// fileReaders has one line for each source that Bright can read.
var fileReaders = map[string]fileReader{
	domain.FilesUnsaved: {
		list: func(ctx context.Context, from domain.FileSource) (domain.FileList, error) {
			list, _, err := listUnsaved(ctx, from)
			return list, err
		},
		diff: diffUnsaved,
	},
	domain.FilesCommit:  {list: listRange, diff: diffRange},
	domain.FilesCompare: {list: listRange, diff: diffRange},
}

func readerFor(from domain.FileSource) (fileReader, error) {
	r, ok := fileReaders[from.Kind]
	if !ok {
		return r, fmt.Errorf("Bright cannot list the files of %s yet", from.Name())
	}
	return r, nil
}

// ListFiles reads a list of changed files from its source. from.Dir is a folder of the repo.
func ListFiles(ctx context.Context, from domain.FileSource) (domain.FileList, error) {
	r, err := readerFor(from)
	if err != nil {
		return domain.FileList{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, unsavedTimeout)
	defer cancel()
	return r.list(ctx, from)
}

// DiffFile reads what is different in one file of such a list.
func DiffFile(ctx context.Context, from domain.FileSource, path string) (domain.FileDiff, error) {
	r, err := readerFor(from)
	if err != nil {
		return domain.FileDiff{}, err
	}
	if path = filepath.Clean(path); !filepath.IsLocal(path) {
		return domain.FileDiff{}, fmt.Errorf("%s is no path inside the worktree", path)
	}
	ctx, cancel := context.WithTimeout(ctx, unsavedTimeout)
	defer cancel()
	return r.diff(ctx, from, path)
}

// read runs git and keeps its answer as it is, up to limit bytes. cut says that there was more.
func (g gitDir) read(ctx context.Context, limit int64, args ...string) (out []byte, cut bool, err error) {
	run, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// fsmonitor would start a program that stays, and a refresh would write the index.
	cmd := exec.CommandContext(run, "git", append([]string{"-C", g.path, "-c", "core.fsmonitor=false", "-c", "diff.autoRefreshIndex=false"}, args...)...)
	var stderr bytes.Buffer
	cmd.Env, cmd.WaitDelay, cmd.Stderr = g.env, time.Second, &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	out, err = io.ReadAll(io.LimitReader(pipe, limit+1))
	if int64(len(out)) > limit {
		cancel()
		_ = cmd.Wait()
		return out[:limit], true, nil
	}
	if failed := cmd.Wait(); failed != nil {
		var exit *exec.ExitError
		if errors.As(failed, &exit) {
			exit.Stderr = stderr.Bytes()
		}
		return nil, false, plainError(ctx, failed)
	}
	return out, false, err
}

// plainError is what went wrong as git says it.
func plainError(ctx context.Context, err error) error {
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return errors.New("git took too long")
	case errors.As(err, &exit):
		first, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
		return errors.New(cmp.Or(first, err.Error()))
	}
	return err
}

// diffUnsaved compares a file on the disk with the last commit. Only a file that git calls
// changed is read.
func diffUnsaved(ctx context.Context, from domain.FileSource, path string) (domain.FileDiff, error) {
	d := domain.FileDiff{Source: from, Path: path}
	g := newGitDir(from.Dir, "GIT_LITERAL_PATHSPECS=1")
	files, noCommit, _, err := g.status(ctx, path)
	if err != nil {
		return d, err
	}
	for _, f := range files {
		if f.Path == path {
			d.Letter = f.Letter
		}
	}
	if d.Letter == "" {
		return d, fmt.Errorf("%s has nothing that is not saved", path)
	}
	if !noCommit {
		if at, err := g.run(ctx, "log", "-1", "--format=%ct", "--", path); err == nil {
			d.CommitAt = unixTime(at)
		}
	}
	if d.Letter == domain.LetterNew || d.Letter == domain.LetterAdded {
		return wholeFile(d)
	}
	out, cut, err := g.read(ctx, diffBytesRead, "diff", "--no-color", "--no-renames", "--no-ext-diff", "--no-textconv", "-U3", "HEAD", "--", path)
	if err != nil {
		return d, err
	}
	parseDiff(&d, string(out), cut)
	return d, nil
}

// wholeFile shows all of a file that git has no version of. A link is not followed.
func wholeFile(d domain.FileDiff) (domain.FileDiff, error) {
	root, err := os.OpenRoot(d.Source.Dir)
	if err != nil {
		return d, err
	}
	defer root.Close()
	info, err := root.Lstat(d.Path)
	if err != nil {
		return d, err
	}
	if !info.Mode().IsRegular() {
		d.Note = "This is no plain file, so nothing is shown"
		if to, err := root.Readlink(d.Path); err == nil {
			d.Note = "A link to " + to
		}
		return d, nil
	}
	file, err := root.Open(d.Path)
	if err != nil {
		return d, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, diffBytesRead))
	switch {
	case err != nil:
		return d, err
	case isBinary(data):
		d.Note = "A binary file of " + sizeText(info.Size()) + ": there are no lines to show"
		return d, nil
	case len(data) == 0:
		d.Note = "An empty file"
		return d, nil
	}
	cut := info.Size() > int64(len(data))
	part := domain.DiffPart{Title: "the whole file"}
	for text := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		if d.Added == diffLinesRead {
			cut = true
			break
		}
		d.Added++
		part.Lines = append(part.Lines, domain.DiffLine{New: d.Added, Kind: "+", Text: lineText(text)})
	}
	d.Parts = []domain.DiffPart{part}
	if cut {
		d.Note = fmt.Sprintf("Only the first %d lines are shown. The file has %s", d.Added, sizeText(info.Size()))
	}
	return d, nil
}

func lineText(text string) string {
	if len(text) > lineBytesRead {
		return strings.ToValidUTF8(text[:lineBytesRead], "") + "…"
	}
	return strings.TrimSuffix(text, "\r")
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// parseDiff reads git's own form of the diff of one file.
func parseDiff(d *domain.FileDiff, text string, cut bool) {
	if cut {
		text = text[:strings.LastIndexByte(text, '\n')+1]
	}
	before, after, shown := 0, 0, 0
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if at, ok := strings.CutPrefix(line, "@@ "); ok {
			numbers, where, _ := strings.Cut(at, " @@")
			_, _ = fmt.Sscanf(numbers, "-%d", &before)
			if _, now, ok := strings.Cut(numbers, "+"); ok {
				_, _ = fmt.Sscanf(now, "%d", &after)
			}
			title := "line " + strconv.Itoa(max(1, after))
			if where = strings.TrimSpace(where); where != "" {
				title += ", in " + where
			}
			d.Parts = append(d.Parts, domain.DiffPart{Title: title})
			continue
		}
		if len(d.Parts) == 0 {
			if strings.HasPrefix(line, "Binary files ") {
				d.Note = "A binary file: there are no lines to show"
			} else if to, ok := strings.CutPrefix(line, "new mode "); ok {
				d.Note = "Its mode changed to " + to
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, `\`) { // "\ No newline at end of file"
			continue
		}
		if shown++; shown > diffLinesRead {
			cut = true
			break
		}
		part := &d.Parts[len(d.Parts)-1]
		l := domain.DiffLine{Text: lineText(line[1:])}
		switch line[0] {
		case '+':
			l.New, l.Kind = after, "+"
			after, d.Added = after+1, d.Added+1
		case '-':
			l.Old, l.Kind = before, "-"
			before, d.Removed = before+1, d.Removed+1
		default:
			l.Old, l.New = before, after
			before, after = before+1, after+1
		}
		part.Lines = append(part.Lines, l)
	}
	switch {
	case cut:
		d.Note = "The diff is long: only its first part is shown"
	case len(d.Parts) == 0 && d.Note == "":
		d.Note = "No line is different"
	}
}
