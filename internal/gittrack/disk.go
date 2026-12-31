package gittrack

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// stamp changes with every write to a file, also with one that sets its time back.
type stamp struct {
	ino             uint64
	size            int64
	written, change int64
	mode            fs.FileMode
}

func stampOf(info fs.FileInfo) stamp {
	s := stamp{size: info.Size(), written: info.ModTime().UnixNano(), mode: info.Mode()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		s.ino, s.change = inodeOf(st)
	}
	return s
}

// snapshot is a worktree folder at one moment, by path from its top.
type snapshot struct {
	files   map[string]stamp // without what git ignores, and without .git
	ignored []string         // folders end in a slash
	repos   []string         // git repos within what git ignores
	empty   int              // folders with nothing in them, which git cannot keep
}

func (s *snapshot) add(path string, info fs.FileInfo) { s.files[path] = stampOf(info) }

func (s *snapshot) nested(paths []string) { s.repos = append(s.repos, paths...) }

func (s *snapshot) ignore(path string) { s.ignored = append(s.ignored, path) }

// countEmpty takes how many entries each folder has.
func (s *snapshot) countEmpty(entries map[string]int) {
	for _, n := range entries {
		if n == 0 {
			s.empty++
		}
	}
}

// isFile is false for a link and for what is not a file at all. It says nothing of the content.
func (s snapshot) isFile(path string) bool { return s.files[path].mode.IsRegular() }

// notKept counts what no copy has.
func (s snapshot) notKept() (ignored, empty int, repos []string) {
	return len(s.ignored), s.empty, s.repos
}

// unknown are the files and links that are not in either of two lists. The names are compared
// by file too: git and the disk can write the same name in two ways.
func (s snapshot) unknown(top string, known ...iter.Seq[string]) []string {
	names, inodes := map[string]bool{}, map[uint64]bool{}
	for _, list := range known {
		for path := range list {
			names[path] = true
		}
	}
	var odd []string
	for path, st := range s.files {
		if !names[path] && (st.mode.IsRegular() || st.mode&os.ModeSymlink != 0) {
			odd = append(odd, path)
		}
	}
	if len(odd) == 0 {
		return nil
	}
	for path := range names {
		if info, err := os.Lstat(filepath.Join(top, path)); err == nil {
			inodes[stampOf(info).ino] = true
		}
	}
	return slices.DeleteFunc(odd, func(path string) bool { return inodes[s.files[path].ino] })
}

// only keeps the files that are in a list.
func (s *snapshot) only(right map[string]bool) {
	maps.DeleteFunc(s.files, func(path string, _ stamp) bool { return !right[path] })
}

// spare leaves out of what git ignores all that has a file from after a moment.
func (s *snapshot) spare(top string, since time.Time) {
	s.ignored = slices.DeleteFunc(s.ignored, func(path string) bool {
		newer := false
		_ = filepath.WalkDir(filepath.Join(top, path), func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, err := d.Info(); err == nil && stampOf(info).change > since.UnixNano() {
				newer = true
				return fs.SkipAll
			}
			return nil
		})
		return newer
	})
}

func (s snapshot) paths() iter.Seq[string] { return maps.Keys(s.files) }

// deleteFrom deletes what git ignores, and the files that are still as they were. What says
// that something is ignored goes last: a removal that is cut off needs it to go on.
func (s snapshot) deleteFrom(top string) {
	for _, path := range s.ignored {
		_ = removeAll(filepath.Join(top, path))
	}
	for _, last := range []bool{false, true} {
		for path, was := range s.files {
			if last != (filepath.Base(path) == ".gitignore") {
				continue
			}
			full := filepath.Join(top, path)
			if info, err := os.Lstat(full); err == nil && stampOf(info) == was {
				_ = remove(full)
			}
		}
	}
}

// look walks through the folder. inside also looks for repos and worktrees within what git ignores.
func (k keeper) look(ctx context.Context, inside bool) (snapshot, error) {
	s := snapshot{files: map[string]stamp{}}
	out, err := k.git.output(ctx, "", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return s, err
	}
	ignored := map[string]bool{}
	for path := range strings.SplitSeq(out, "\x00") {
		if path != "" {
			s.ignore(path)
			ignored[strings.TrimSuffix(path, "/")] = true
		}
	}
	entries := map[string]int{} // of each folder
	err = filepath.WalkDir(k.path, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if full == k.path {
			return nil
		}
		path, err := filepath.Rel(k.path, full)
		if err != nil {
			return err
		}
		entries[filepath.Dir(path)]++
		switch {
		case path == ".git":
			return nil
		case d.Name() == ".git":
			return fmt.Errorf("%s is a git repo or worktree of its own: take it out first", filepath.Dir(path))
		case ignored[path]:
			if !d.IsDir() {
				return nil
			}
			if inside {
				repos, err := reposIn(full, path)
				if err != nil {
					return err
				}
				s.nested(repos)
			}
			return fs.SkipDir
		case d.IsDir():
			entries[path] += 0
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		s.add(path, info)
		return nil
	})
	s.countEmpty(entries)
	return s, err
}

// reposIn finds the git repos in a folder. A checkout that belongs to a repo elsewhere, which has
// a file as its .git, is an error.
func reposIn(full, path string) (repos []string, err error) {
	err = filepath.WalkDir(full, func(at string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(full, at)
		if err == nil && d.Name() == ".git" && d.Type().IsRegular() {
			return fmt.Errorf("%s is a worktree of its own: remove that one first", filepath.Join(path, filepath.Dir(rel)))
		}
		if err == nil && d.IsDir() && strings.HasSuffix(d.Name(), ".git") && isStore(at) {
			if d.Name() == ".git" {
				rel = filepath.Dir(rel)
			}
			repos = append(repos, filepath.Join(path, rel))
			return fs.SkipDir
		}
		if err != nil && d != nil && d.IsDir() {
			return fs.SkipDir // ignored, and not readable: git would not keep it either
		}
		return nil
	})
	return repos, err
}

// isStore reports whether a folder is where git keeps the commits of a repo.
func isStore(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// differs names a file that is not as it was, or nothing.
func (s snapshot) differs(now snapshot) string {
	for path, old := range s.files {
		if f, ok := now.files[path]; !ok || f != old {
			return path
		}
	}
	for path := range now.files {
		if _, ok := s.files[path]; !ok {
			return path
		}
	}
	return ""
}

// hash fills in what the files are on disk, with one git process for all. write also puts their
// content into the git store, to the byte: no filter and no line ending rule touches it.
func (k keeper) hash(ctx context.Context, files map[string]diskFile, write bool) error {
	links, err := os.MkdirTemp("", "mabuchii-links-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(links)
	var names []string
	var in strings.Builder
	for path, f := range files {
		if f.gone {
			continue
		}
		full := filepath.Join(k.path, path)
		info, err := os.Lstat(full)
		if err != nil {
			return err
		}
		switch {
		case info.Mode().IsRegular():
			f.mode = "100644"
			if info.Mode()&0o100 != 0 {
				f.mode = "100755"
			}
		case info.Mode()&os.ModeSymlink != 0:
			f.mode = "120000"
			to, err := os.Readlink(full)
			if err != nil {
				return err
			}
			full = filepath.Join(links, fmt.Sprint(len(names)))
			if err := os.WriteFile(full, []byte(to), 0o600); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a file that git can keep", path)
		}
		files[path] = f
		names = append(names, path)
		in.WriteString(quoted(full) + "\n")
	}
	if len(names) == 0 {
		return nil
	}
	args := []string{"hash-object", "--no-filters", "--stdin-paths"}
	if write {
		args = append(args, "-w")
	}
	out, err := k.git.output(ctx, in.String(), args...)
	if err != nil {
		return err
	}
	hashes := strings.Fields(out)
	if len(hashes) != len(names) {
		return errors.New("git did not read all files")
	}
	for i, path := range names {
		f := files[path]
		f.hash = hashes[i]
		files[path] = f
	}
	return nil
}

// quoted is a path as git reads it from a list with one path on each line.
func quoted(path string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(path) {
		if c := path[i]; c < ' ' || c == '"' || c == '\\' {
			fmt.Fprintf(&b, `\%03o`, c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// countLines is 0 for a file that is not text.
func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	if head, _ := r.Peek(8000); bytes.IndexByte(head, 0) >= 0 {
		return 0, nil
	}
	buf, n, last := make([]byte, 64<<10), 0, byte('\n')
	for {
		got, err := r.Read(buf)
		if got > 0 {
			n, last = n+bytes.Count(buf[:got], []byte{'\n'}), buf[got-1]
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if last != '\n' {
		n++
	}
	return n, nil
}
