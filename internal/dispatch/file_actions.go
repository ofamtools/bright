package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

type fileReplaced struct {
	Path string `json:"path"`
	Kept string `json:"kept"` // where the old file is, or empty when there was none
}

type textsAdded struct {
	Path  string `json:"path"`
	Added int    `json:"added"`
	// AlreadyThere is how many were in the file before, in the same words.
	AlreadyThere int `json:"alreadyThere"`
}

// dispatchFile changes a file whole: who reads it sees the old one or the new one, never a
// part. All changes in a folder wait for each other, also those of other programs of Mabuchii.
func (d *Dispatcher) dispatchFile(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path, err := wholeFile("path", strArg(args, "path"))
	if err != nil {
		return Result{}, err
	}
	folders := []string{filepath.Dir(path)}
	keep := ""
	if actionID == "file.replace" {
		if keep, err = keepPath(path, strArg(args, "keep")); err != nil {
			return Result{}, err
		}
		if dir := filepath.Dir(keep); !sameFile(dir, folders[0]) && isFolder(dir) {
			folders = append(folders, dir)
		}
	}
	slices.Sort(folders) // two that need the same ones must not wait for each other
	for _, dir := range folders {
		unlock, err := lockFolder(ctx, dir)
		if err != nil {
			return Result{}, err
		}
		defer unlock()
	}
	switch actionID {
	case "file.replace":
		res, err := replaceFile(ctx, actionID, path, keep, args)
		if err == nil {
			d.writeInstalled(ctx, domain.ResolveCwd(strArg(args, "with")))
		}
		return res, err
	case "file.add_texts":
		return addTexts(ctx, actionID, path, args)
	case "file.write":
		return writeText(ctx, actionID, path, args)
	case "file.set_value":
		return setFileValue(ctx, actionID, path, args)
	}
	return Result{}, fmt.Errorf("unknown action %q", actionID)
}

// wholeFile is the file that a path means. A link stays, and what it points to is changed. The
// daemon has a folder of its own, so a path without one would mean something else there.
func wholeFile(name, path string) (string, error) {
	path = domain.ResolveCwd(path)
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s must be a whole path that starts with / or ~/, not %q", name, path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr == nil {
			return "", fmt.Errorf("%s is a link to a file that is not there", path)
		}
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", path)
	}
	return filepath.EvalSymlinks(path)
}

func lockFolder(ctx context.Context, dir string) (unlock func(), err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("lock the folder %s: %w", dir, err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// keepPath is where the old file goes. Links to its folder are followed, so that there is one
// name for each file.
func keepPath(path, given string) (string, error) {
	keep := domain.ResolveCwd(cmp.Or(given, path+".old"))
	if !filepath.IsAbs(keep) {
		return "", fmt.Errorf("keep must be a whole path that starts with / or ~/, not %q", keep)
	}
	keep = filepath.Clean(keep)
	if dir, err := filepath.EvalSymlinks(filepath.Dir(keep)); err == nil {
		keep = filepath.Join(dir, filepath.Base(keep))
	}
	return keep, nil
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func replaceFile(ctx context.Context, actionID, path, keep string, args map[string]any) (Result, error) {
	with, err := wholeFile("with", strArg(args, "with"))
	if err != nil {
		return Result{}, err
	}
	if info, err := os.Lstat(keep); err == nil && !info.Mode().IsRegular() {
		return Result{}, fmt.Errorf("the old file can not be kept at %s: that is not a file", keep)
	}
	if sameFile(keep, with) {
		return Result{}, fmt.Errorf("the old file can not be kept at %s: that is %s itself", keep, with)
	}
	kept := sameFile(keep, path) // by a try that was killed before it replaced the file
	if kept && !isOwnName(keep, path) {
		return Result{}, fmt.Errorf("the old file can not be kept at %s: that is %s itself", keep, path)
	}
	removeLeftovers(path, with)
	removeLeftovers(keep, with)
	info, err := os.Stat(with)
	if err != nil {
		return Result{}, err
	}
	out := fileReplaced{Path: path}
	if same, err := sameContent(path, with); err != nil {
		return Result{}, err
	} else if same {
		// Done before, for example by a try that was cut off. The old file that is kept stays:
		// keeping now would put the new one in its place.
		if _, err := os.Stat(keep); err == nil {
			out.Kept = keep
		}
		return Result{ActionID: actionID, Message: path + " is that file already", Done: out}, nil
	}
	if canRun(path) == nil {
		if why := canRun(with); why != nil {
			return Result{}, fmt.Errorf("nothing is replaced: %s can be run and %s can not, %w", path, with, why)
		}
	}
	fresh, err := copyBeside(path, with, info.Mode().Perm())
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(fresh) // after the move there is nothing left of it
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if _, err := os.Stat(path); err == nil {
		if !kept {
			if err := keepFile(path, keep); err != nil {
				return Result{}, fmt.Errorf("nothing is replaced, the old file could not be kept: %w", err)
			}
		}
		out.Kept = keep
	}
	if err := moveIn(fresh, path); err != nil {
		return Result{}, err
	}
	said := "Replaced " + path
	if out.Kept != "" {
		said += ", the old one is " + out.Kept
	}
	return Result{ActionID: actionID, Message: said, Done: out}, nil
}

func addTexts(ctx context.Context, actionID, path string, args map[string]any) (Result, error) {
	texts, err := textList(args["texts"])
	if err != nil {
		return Result{}, err
	}
	out := textsAdded{Path: path}
	mode := fs.FileMode(0o644)
	old, err := os.ReadFile(path)
	if err == nil {
		info, serr := os.Stat(path)
		if serr != nil {
			return Result{}, serr
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Result{}, err
	}
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		old = append(old, '\n')
	}
	var added bytes.Buffer
	for _, text := range texts {
		line := strings.TrimRight(text, "\n") + "\n"
		if hasLines(old, line) || hasLines(added.Bytes(), line) {
			out.AlreadyThere++ // a step that runs again must not add it twice
			continue
		}
		added.WriteString(line)
		out.Added++
	}
	said := fmt.Sprintf("Put %d texts into %s", out.Added, path)
	if out.AlreadyThere > 0 {
		said += fmt.Sprintf(", %d were there already", out.AlreadyThere)
	}
	if out.Added == 0 {
		return Result{ActionID: actionID, Message: said, Done: out}, nil
	}
	var whole []byte
	if strArg(args, "at") == "start" {
		whole = append(added.Bytes(), old...)
	} else {
		whole = append(old, added.Bytes()...)
	}
	fresh, err := writeBeside(path, bytes.NewReader(whole), mode)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(fresh)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := moveIn(fresh, path); err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: said, Done: out}, nil
}

// hasLines is whether the lines of text stand together in whole. Both end with a line end.
func hasLines(whole []byte, text string) bool {
	return bytes.Contains(append([]byte("\n"), whole...), []byte("\n"+text))
}

// textList takes a list as MCP and steps give it, and as the CLI does.
func textList(value any) ([]string, error) {
	switch v := value.(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]string, len(v))
		for i, item := range v {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("text %d is no text", i+1)
			}
			out[i] = text
		}
		return out, nil
	case string:
		if text := strings.TrimSpace(v); strings.HasPrefix(text, "[") {
			var list []any
			if err := json.Unmarshal([]byte(text), &list); err != nil {
				return nil, fmt.Errorf("texts starts like a list but is none (%w); a text that starts with [ goes into a list: [\"[text\"]", err)
			}
			return textList(list)
		}
		return []string{v}, nil
	case nil:
		return nil, errors.New("texts is missing")
	}
	return nil, errors.New("texts must be a list of texts")
}

func sameFile(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return filepath.Clean(a) == filepath.Clean(b) || errX == nil && errY == nil && os.SameFile(x, y)
}

// isOwnName is whether two paths to one file are two entries on the disk, and not two ways to
// write one: many disks take PROG for prog.
func isOwnName(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return false
	}
	entries, err := os.ReadDir(filepath.Dir(a))
	return err == nil && slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == filepath.Base(a) })
}

// sameContent is also about who may run it. A file that is not there is like no other.
func sameContent(path, with string) (bool, error) {
	a, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := os.Open(with)
	if err != nil {
		return false, err
	}
	defer b.Close()
	x, errX := a.Stat()
	y, errY := b.Stat()
	if err := errors.Join(errX, errY); err != nil {
		return false, err
	}
	if x.Size() != y.Size() || x.Mode() != y.Mode() {
		return false, nil
	}
	partA, partB := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		n, errA := io.ReadFull(a, partA)
		m, errB := io.ReadFull(b, partB)
		if !bytes.Equal(partA[:n], partB[:m]) {
			return false, nil
		}
		if errA != nil || errB != nil {
			ends := func(err error) bool {
				return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
			}
			if ends(errA) && ends(errB) {
				return true, nil
			}
			return false, errors.Join(errA, errB)
		}
	}
}

func copyBeside(path, from string, mode fs.FileMode) (string, error) {
	src, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer src.Close()
	return writeBeside(path, src, mode)
}

// removeLeftovers clears away what killed tries wrote beside path. The caller has the lock of the
// folder, so nobody is at work there. The file but stays, whatever its name is.
func removeLeftovers(path, but string) {
	dir, start := filepath.Dir(path), newName(path)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if number, ok := strings.CutPrefix(e.Name(), start); ok && number != "" && strings.Trim(number, "0123456789") == "" && !sameFile(filepath.Join(dir, e.Name()), but) {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// newName is how the name of a file starts that will be moved to path. A number follows.
func newName(path string) string { return "." + filepath.Base(path) + ".new-" }

// writeBeside writes a file in the folder of path, from where one move brings it to path.
func writeBeside(path string, from io.Reader, mode fs.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), newName(path)+"*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, from)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// keepFile puts the file of path at keep as well, also in one move. A link to it costs no
// space and no time; another disk needs a copy.
func keepFile(path, keep string) error {
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(keep), newName(keep)+"*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	link := filepath.Join(dir, filepath.Base(keep))
	if os.Link(path, link) == nil {
		return moveIn(link, keep)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	fresh, err := copyBeside(keep, path, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer os.Remove(fresh)
	return moveIn(fresh, keep)
}

// moveIn moves a file to path and has the disk know it before it returns.
func moveIn(from, path string) error {
	if err := os.Rename(from, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil // the move is done
	}
	defer dir.Close()
	_ = dir.Sync() // some disks do not have that
	return nil
}
