package gittrack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// ignoredDays is how long a copy of what git ignores stays.
	ignoredDays = 7
	// ignoredLimit is the most that is copied. With more than that the worktree stays.
	ignoredLimit = 200 << 20

	ignoredTime = "20060102-150405.000"
	ignoredMark = "-ignored-"
)

// IsOwnLock reports whether a worktree is locked because Mabuchii is removing it.
func IsOwnLock(reason string) bool { return strings.HasPrefix(strings.TrimSpace(reason), lockReason) }

// canBeMadeAgain is for what a program puts there again by itself, such as node_modules.
func canBeMadeAgain(path string) bool {
	return slices.ContainsFunc(madeAgain, func(part string) bool { return strings.Contains("/"+path+"/", part) })
}

// ignoredCopy is a copy of what git ignores in a worktree and what nothing can make again. It is
// not in the git store: that can be read by others on this Mac, and pushed, and such a file is
// often one with a password.
type ignoredCopy struct {
	folder string
	files  map[string]stamp // as they were when they were copied
	groups int              // of the files and folders that git names, how many are in it
}

func (c ignoredCopy) any() bool { return len(c.files) > 0 }

func (c ignoredCopy) names() []string { return slices.Sorted(maps.Keys(c.files)) }

// drop takes a copy away when the worktree stays after all.
func (c ignoredCopy) drop() {
	if c.folder != "" {
		_ = os.RemoveAll(c.folder)
	}
}

// into tells about the copy where the rest of what was kept is told.
func (c ignoredCopy) into(kept Kept) Kept {
	kept.What.Ignored -= c.groups
	if c.any() {
		kept.Notes = append(kept.Notes, fmt.Sprintf("a copy of what git ignores is in %s for %d days: %s", c.folder, ignoredDays, some(c.names())))
	}
	return kept
}

// make makes the folder for it, which only the user can read.
func (c *ignoredCopy) make(folder string) error {
	if err := os.MkdirAll(filepath.Dir(folder), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		return err // it is not ours, so drop must not know it
	}
	c.folder = folder
	return nil
}

func (c ignoredCopy) take(ctx context.Context, top, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return copyFile(filepath.Join(top, path), filepath.Join(c.folder, path))
}

// asked reports whether a copy was asked for; there can be nothing in it.
func (c ignoredCopy) asked() bool { return c.files != nil }

// matches is an error when one of the files is not as it was copied.
func (c ignoredCopy) matches(now map[string]stamp) error {
	for _, path := range slices.Sorted(maps.Keys(now)) {
		if now[path] != c.files[path] {
			return fmt.Errorf("%s changed while the copy was made: is an agent at work there?", path)
		}
	}
	return nil
}

// hasStill is an error when the folder has something that is not in the copy.
func (k keeper) hasStill(ctx context.Context, c ignoredCopy) error {
	if !c.asked() {
		return nil
	}
	disk, err := k.look(ctx, false)
	if err != nil {
		return err
	}
	now, _, _, err := disk.precious(ctx, k.path)
	if err != nil {
		return err
	}
	return c.matches(now)
}

// precious are the files within what git ignores that nothing can make again.
func (s snapshot) precious(ctx context.Context, top string) (files map[string]stamp, size int64, groups int, err error) {
	files = map[string]stamp{}
	for _, start := range s.ignored {
		before := len(files)
		err := filepath.WalkDir(filepath.Join(top, start), func(at string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("what git ignores cannot be read: %w", err)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			path, err := filepath.Rel(top, at)
			if err != nil {
				return err
			}
			switch {
			case canBeMadeAgain(path) && d.IsDir():
				return fs.SkipDir
			case d.IsDir() || canBeMadeAgain(path) || !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0: // a socket holds nothing
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			files[path] = stampOf(info)
			size += info.Size()
			return nil
		})
		if err != nil {
			return nil, 0, 0, err
		}
		if len(files) > before {
			groups++
		}
	}
	return files, size, groups, nil
}

// copyIgnored makes the copy in a new folder in dir, which only the user can read.
func (k keeper) copyIgnored(ctx context.Context, disk snapshot, dir, name string) (ignoredCopy, error) {
	if dir == "" {
		return ignoredCopy{}, nil
	}
	dropOldCopies(dir, time.Now())
	files, size, groups, err := disk.precious(ctx, k.path)
	c := ignoredCopy{files: files, groups: groups}
	if err != nil || !c.any() {
		return c, err
	}
	if size > ignoredLimit {
		return c, fmt.Errorf("git ignores %s, which is in no commit and with %d MB too big for a copy. Move it away or delete it first", some(c.names()), size>>20)
	}
	if err := c.make(filepath.Join(dir, refName(name)+ignoredMark+time.Now().UTC().Format(ignoredTime))); err != nil {
		return c, err
	}
	for _, path := range c.names() {
		if err := c.take(ctx, k.path, path); err != nil {
			c.drop()
			return c, fmt.Errorf("%s, which git ignores, could not be copied: %w", path, err)
		}
	}
	if err := k.hasStill(ctx, c); err != nil {
		c.drop()
		return c, err
	}
	return c, nil
}

// copyFile copies a file or a link. Only the user can read the copy.
func copyFile(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(target, to)
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600|info.Mode()&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

// dropOldCopies takes away the copies whose days are over. It goes by the name that Mabuchii gave
// them, and leaves alone what has another one.
func dropOldCopies(dir string, now time.Time) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		at := strings.LastIndex(e.Name(), ignoredMark)
		if at < 0 || !e.IsDir() {
			continue
		}
		made, err := time.Parse(ignoredTime, e.Name()[at+len(ignoredMark):])
		if err == nil && now.Sub(made) > ignoredDays*24*time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
