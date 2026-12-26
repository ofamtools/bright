package gittrack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tree adds a worktree on a branch of its own, with three files in its first commit.
func (l *lab) tree(branch string) string {
	l.Helper()
	path := filepath.Join(l.dir, branch)
	l.git(l.repo, "worktree", "add", "-q", "-b", branch, path)
	return path
}

func (l *lab) put(dir, name, text string) {
	l.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		l.Fatal(err)
	}
}

// back follows the commands that Keep gives, after the worktree and its branch are gone.
func (l *lab) back(wt, branch string, kept Kept) string {
	l.Helper()
	l.git(l.repo, "worktree", "remove", "--force", wt)
	l.git(l.repo, "branch", "-D", branch)
	for _, command := range kept.Restore {
		l.git(l.repo, strings.Fields(command)[3:]...)
	}
	return wt + "-kept"
}

func TestKeepBringsBackEveryKindOfUnsavedFile(t *testing.T) {
	l := newLab(t)
	for _, name := range []string{"changed", "staged", "deleted", "run.sh"} {
		l.commit(l.repo, name, "old\n")
	}
	l.commit(l.repo, ".gitignore", "*.log\n")
	wt := l.tree("work")
	l.put(wt, "changed", "one\r\ntwo\r\n")
	l.put(wt, "staged", "staged\n")
	l.git(wt, "add", "staged")
	l.put(wt, "staged", "newer\n")
	l.put(wt, "new file*.txt", "a\nb")
	l.put(wt, "build.log", "x")
	if err := os.Remove(filepath.Join(wt, "deleted")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(wt, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("changed", filepath.Join(wt, "link")); err != nil {
		t.Fatal(err)
	}
	// Git would turn the line ends of this file around. The copy has them as they are.
	l.git(l.repo, "config", "core.autocrlf", "input")
	before := l.git(wt, "status", "--porcelain")

	kept, err := Keep(t.Context(), wt, "work", "main", "wt-1")
	if err != nil {
		t.Fatal(err)
	}
	if kept.What.Files != 6 || kept.What.Ignored != 1 || kept.What.Commits != 0 || !strings.HasPrefix(kept.Ref, KeptRefs+"wt-1-") {
		t.Errorf("kept %+v", kept)
	}
	if now := l.git(wt, "status", "--porcelain"); now != before {
		t.Errorf("the worktree changed from\n%s\nto\n%s", before, now)
	}
	if got := l.git(l.repo, "show", kept.Ref+"/files^2:staged"); got != "staged" {
		t.Errorf("the staged version is %q", got)
	}
	if n := l.git(l.repo, "cat-file", "-s", kept.Ref+"/files:changed"); n != "10" {
		t.Errorf("the changed file has %s bytes in the copy, not 10", n)
	}
	got := l.back(wt, "work", kept)
	for name, want := range map[string]string{"changed": "one\r\ntwo\r\n", "staged": "newer\n", "new file*.txt": "a\nb", "link": "one\r\ntwo\r\n"} {
		if text, err := os.ReadFile(filepath.Join(got, name)); err != nil || string(text) != want {
			t.Errorf("%s came back as %q, %v", name, text, err)
		}
	}
	if info, err := os.Stat(filepath.Join(got, "run.sh")); err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("run.sh came back without its mode: %v", err)
	}
	for _, name := range []string{"deleted", "build.log"} {
		if _, err := os.Stat(filepath.Join(got, name)); err == nil {
			t.Errorf("%s came back", name)
		}
	}
}

func TestKeepBringsBackAnUnmergedBranch(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	l.commit(wt, "a", "1")
	l.commit(wt, "b", "2")
	tip := l.git(wt, "rev-parse", "HEAD")
	kept, err := Keep(t.Context(), wt, "work", "main", "wt-1")
	if err != nil || kept.What.Commits != 2 || kept.What.Files != 0 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
	l.back(wt, "work", kept)
	if got := l.git(l.repo, "rev-parse", "work"); got != tip {
		t.Errorf("the branch came back at %s, not at %s", got, tip)
	}

	// Commits that were made on no branch at all are in even more danger.
	loose := l.tree("loose")
	l.git(loose, "checkout", "-q", "--detach")
	l.commit(loose, "c", "3")
	tip = l.git(loose, "rev-parse", "HEAD")
	kept, err = Keep(t.Context(), loose, "loose", "main", "wt-2")
	if err != nil || kept.What.Commits != 1 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
	l.back(loose, "loose", kept)
	if got := l.git(l.repo, "rev-parse", "loose-kept"); got != tip {
		t.Errorf("the loose commit came back at %s, not at %s", got, tip)
	}
}

func TestKeepRefusesWhatItCannotCopy(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	l.put(wt, "secret", "x")
	if err := os.Chmod(filepath.Join(wt, "secret"), 0); err != nil {
		t.Fatal(err)
	}
	if kept, err := Keep(t.Context(), wt, "work", "main", "wt-1"); err == nil {
		t.Errorf("a file that cannot be read counts as kept: %+v", kept)
	}
	_ = os.Remove(filepath.Join(wt, "secret"))

	inner := filepath.Join(wt, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(inner, "init", "-q")
	l.commit(inner, "a", "1")
	if _, err := Keep(t.Context(), wt, "work", "main", "wt-1"); err == nil || !strings.Contains(err.Error(), "inner") {
		t.Errorf("a repo inside the worktree: %v", err)
	}
}
