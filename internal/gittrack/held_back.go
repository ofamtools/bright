package gittrack

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// HeldBack is how far the main folder of a repo is behind, and what keeps it there.
type HeldBack struct {
	behind, own int
	files       []string
	open        string
}

// Behind is how many commits the folder lacks.
func (h HeldBack) Behind() int { return h.behind }

// Files are those that are not saved and that the missing commits change too.
func (h HeldBack) Files() []string { return slices.Clone(h.files) }

// Why says in a few words what is in the way, and is empty when nothing is.
func (h HeldBack) Why() string {
	if h.behind == 0 {
		return ""
	}
	var out []string
	if h.open != "" {
		out = append(out, h.open)
	}
	if n := len(h.files); n > 0 {
		out = append(out, counted(n, "unsaved file"))
	}
	if h.own > 0 {
		out = append(out, counted(h.own, "commit")+" that origin lacks")
	}
	return strings.Join(out, ", ")
}

func counted(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// ReadHeldBack compares a folder with the commit that it should be at. It only reads.
func ReadHeldBack(ctx context.Context, folder, to string) (HeldBack, error) {
	g, h := newGitDir(folder), HeldBack{}
	out, err := g.run(ctx, "rev-list", "--left-right", "--count", "HEAD..."+to, "--")
	if err != nil {
		return h, err
	}
	own, behind, _ := strings.Cut(out, "\t")
	if h.own, err = strconv.Atoi(own); err != nil {
		return h, err
	}
	if h.behind, err = strconv.Atoi(behind); err != nil || h.behind == 0 {
		return h, err
	}
	admin, err := g.run(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return h, err
	}
	for name, what := range map[string]string{"MERGE_HEAD": "a merge that is not finished", "CHERRY_PICK_HEAD": "a cherry-pick that is not finished"} {
		if _, err := os.Lstat(filepath.Join(admin, name)); err == nil {
			h.open = what
		}
	}
	dirty, _, _, err := g.status(ctx)
	if err != nil || len(dirty) == 0 {
		return h, err
	}
	if out, err = g.exact(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "HEAD", to); err != nil {
		return h, err
	}
	// In lower case, because on a Mac two names that differ only in that are one file.
	changed := map[string]bool{} // and the folders that they are in
	for path := range strings.SplitSeq(strings.ToLower(out), "\x00") {
		if path == "" {
			continue
		}
		changed[path] = true
		for at := filepath.Dir(path); at != "."; at = filepath.Dir(at) {
			if _, known := changed[at]; !known {
				changed[at] = false
			}
		}
	}
	for _, f := range dirty {
		if inTheWay(strings.ToLower(f.Path), f, changed) {
			h.files = append(h.files, f.Path)
		}
	}
	return h, nil
}

// inTheWay reports whether a file is changed on both sides, or is where the other side has a folder
// or the other way round.
func inTheWay(path string, f domain.ChangedFile, changed map[string]bool) bool {
	if f.Letter == domain.LetterDeleted && f.Staged == "" {
		return false // git writes the newer one there
	}
	if _, both := changed[strings.TrimSuffix(path, "/")]; both {
		return true
	}
	for at := filepath.Dir(path); f.IsNew() && at != "."; at = filepath.Dir(at) {
		if changed[at] {
			return true
		}
	}
	return false
}
