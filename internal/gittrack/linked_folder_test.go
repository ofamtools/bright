package gittrack

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindLinkedKeepsTheSpacesOfNames(t *testing.T) {
	l := newLab(t)
	for _, name := range []string{"wt", "wt "} {
		wt := filepath.Join(l.dir, name)
		l.git(l.repo, "worktree", "add", "-q", "--detach", wt)
		for _, sub := range []string{"", "docs", " docs", "docs ", " docs/in"} {
			dir := filepath.Join(wt, sub)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			got, ok, err := FindLinked(t.Context(), dir)
			if want := (LinkedFolder{Folder: dir, Worktree: wt, Main: l.repo}); err != nil || !ok || got != want {
				t.Errorf("%q: %+v %v %v", dir, got, ok, err)
			}
		}
	}
}
