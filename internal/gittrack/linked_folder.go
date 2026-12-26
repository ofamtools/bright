package gittrack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LinkedFolder is a folder inside a worktree that git has beside the main folder of a repo.
type LinkedFolder struct {
	Folder   string // as a program sees it that runs there
	Worktree string // the top folder of the worktree
	Main     string // the main folder of the repo
}

// FindLinked asks git about a folder. ok is false outside a repo, in the main folder, and for a
// worktree of a bare repo. A folder that only says that it belongs to a repo is not enough: the
// repo must have it in its own list.
func FindLinked(ctx context.Context, dir string) (found LinkedFolder, ok bool, err error) {
	asked, err := os.Stat(dir)
	if err != nil || !asked.IsDir() {
		return found, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	g := newGitDir(dir)
	top, err := g.exact(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return found, false, ctx.Err() // no repo, or git did not answer in time
	}
	within, err := g.exact(ctx, "rev-parse", "--show-prefix")
	if err != nil {
		return found, false, err
	}
	list, err := listCheckouts(ctx, dir)
	if err != nil {
		return found, false, err
	}
	if len(list) == 0 || list[0].bare {
		return found, false, nil
	}
	here, err := os.Stat(top)
	if err != nil {
		return found, false, err
	}
	for _, c := range list[1:] {
		if there, err := os.Stat(c.path); err == nil && os.SameFile(here, there) {
			top = canonical(top)
			folder := filepath.Join(top, strings.TrimSuffix(within, "/"))
			if named, err := os.Stat(folder); err != nil || !os.SameFile(asked, named) {
				return found, false, err // never another folder than the one asked about
			}
			return LinkedFolder{Folder: folder, Worktree: top, Main: list[0].path}, true, nil
		}
	}
	return found, false, nil
}
