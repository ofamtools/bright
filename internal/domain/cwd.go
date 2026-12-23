package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ResolveCwd turns a stored or typed folder into the path handed to a process:
// surrounding whitespace is trimmed and a leading `~` or `~/` becomes the user's
// home. Empty stays empty so callers keep their own defaults.
func ResolveCwd(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir != "~" && !strings.HasPrefix(dir, "~/") {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return dir
	}
	return filepath.Join(home, dir[1:])
}

// ShortCwd is the reverse of ResolveCwd, for showing a path: the user's home becomes `~`.
func ShortCwd(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	if rest, ok := strings.CutPrefix(dir, home); ok && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return dir
}

// CheckCwd reports a resolved folder that a process cannot start in. Without it
// exec blames the binary ("fork/exec /bin/sh: no such file or directory").
func CheckCwd(dir string) error {
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("folder does not exist: %s", dir)
	case err != nil:
		return fmt.Errorf("cannot open folder %s: %w", dir, err)
	case !info.IsDir():
		return fmt.Errorf("not a folder: %s", dir)
	}
	return nil
}
