package gitwork

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// release puts commits on origin from another folder, so that the main one stays behind.
func (l *lab) release(files map[string]string) (commit string) {
	l.Helper()
	folder := filepath.Join(l.dir, "release")
	l.git(l.repo, "worktree", "add", "-q", "--detach", folder, "origin/main")
	for name, text := range files {
		commit = l.commit(folder, name, text)
	}
	l.git(folder, "push", "-q", "origin", "HEAD:main")
	l.git(l.repo, "worktree", "remove", folder)
	return commit
}

func (l *lab) is(dir string, want map[string]string) {
	l.Helper()
	for name, text := range want {
		if got := l.read(dir, name); got != text {
			l.Errorf("%s is %q, want %q", name, got, text)
		}
	}
}

func TestTheMainFolderMovesOnAroundUnsavedWork(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "mine", "1\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	l.file(l.repo, "mine", "unsaved\n")
	l.file(l.repo, "draft", "unsaved\n")
	to := l.release(map[string]string{"list": "newer\n"})
	l.must(In(l.repo, "").MoveOn(t.Context()))
	if head := l.git(l.repo, "rev-parse", "main"); head != to {
		t.Fatalf("it is at %s", head)
	}
	l.is(l.repo, map[string]string{"list": "newer\n", "mine": "unsaved\n", "draft": "unsaved\n"})

	// The next one changes a file that is not saved here, and brings one that git ignores here.
	for _, name := range []string{"secret", "mine"} {
		l.release(map[string]string{name: "from origin\n"})
		l.file(l.repo, ".git/info/exclude", "secret\n")
		l.file(l.repo, "secret", "only here\n")
		if err := In(l.repo, "").MoveOn(t.Context()); err == nil || l.git(l.repo, "rev-parse", "main") != to {
			t.Errorf("%s did not stop it: %v", name, err)
		}
		l.is(l.repo, map[string]string{"list": "newer\n", "mine": "unsaved\n", "secret": "only here\n"})
	}
}

func TestUnsavedWorkGoesOnABranch(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "gone", "1\n")
	l.commit(l.repo, "half", "1\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	own := l.commit(l.repo, "own", "only here\n")
	to := l.release(map[string]string{"list": "newer\n", "new": "from origin\n", "half": "from origin\n"})
	l.file(l.repo, "list", "unsaved\n")
	l.file(l.repo, "new", "unsaved\n")
	l.file(l.repo, "sub/näme with *", "unsaved\n")
	l.file(l.repo, "half", "staged\n")
	l.git(l.repo, "add", "half")
	l.file(l.repo, "half", "later\n")
	l.git(l.repo, "rm", "-q", "gone")
	before := l.git(l.repo, "status", "--porcelain")

	save := func(quiet time.Duration) (string, error) {
		return In(l.repo, "").SaveAndMoveOn(t.Context(), "saved", quiet)
	}
	_, err := save(time.Minute)
	l.refused(err, "a moment ago")
	l.file(l.repo, ".git/index.lock", "")
	_, err = save(0)
	l.refused(err, "another git command")
	l.must(os.Remove(filepath.Join(l.repo, ".git/index.lock")))
	// What git has no copy of and cannot see stops it too, and everything is as it was.
	l.git(l.repo, "update-index", "--assume-unchanged", "own")
	l.release(map[string]string{"own": "from origin\n"})
	_, err = save(0)
	l.refused(err, "own")
	if now := l.git(l.repo, "status", "--porcelain"); now != before || l.git(l.repo, "branch", "--list", "saved*") != "" {
		t.Fatalf("it was\n%s\nand is\n%s", before, now)
	}
	l.git(l.repo, "update-index", "--no-assume-unchanged", "own")
	to = l.git(l.repo, "rev-parse", "origin/main")

	l.git(l.repo, "branch", "saved")
	branch, err := save(0)
	l.must(err)
	if branch != "saved-2" || l.git(l.repo, "rev-parse", "HEAD") != to || l.git(l.repo, "status", "--porcelain") != "" || l.git(l.repo, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatalf("%s: %s", branch, l.git(l.repo, "status"))
	}
	l.is(l.repo, map[string]string{"list": "newer\n", "new": "from origin\n", "half": "from origin\n", "own": "from origin\n", "gone": "1\n", "sub/näme with *": ""})
	if on := l.git(l.bare, "branch", "--list"); on != "* main" {
		t.Errorf("pushed: %s", on)
	}
	if staged := l.git(l.repo, "show", "saved-2^:half"); staged != "staged" || l.git(l.repo, "rev-parse", "saved-2^^") != own {
		t.Errorf("what was staged is %q", staged)
	}
	l.git(l.repo, "checkout", "-q", "saved-2")
	l.is(l.repo, map[string]string{"list": "unsaved\n", "new": "unsaved\n", "half": "later\n", "own": "only here\n", "gone": "", "sub/näme with *": "unsaved\n"})
}

// A file that left the index and is ignored now is in no commit, although the last one has its name.
func TestAnIgnoredFileThatWasTrackedIsNotWrittenOver(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "config", "1\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	head := l.git(l.repo, "rev-parse", "HEAD")
	l.release(map[string]string{"list": "newer\n"})
	l.git(l.repo, "rm", "-q", "config")
	l.file(l.repo, ".git/info/exclude", "config\n")
	l.file(l.repo, "config", "only here\n")
	before := l.git(l.repo, "status", "--porcelain")

	_, err := In(l.repo, "").SaveAndMoveOn(t.Context(), "saved", 0)
	l.is(l.repo, map[string]string{"config": "only here\n", "list": "1\n2\n3\n"})
	l.refused(err, "config")
	if now := l.git(l.repo, "status", "--porcelain"); now != before || l.git(l.repo, "rev-parse", "HEAD") != head || l.git(l.repo, "branch", "--list", "saved*") != "" {
		t.Errorf("it was\n%s\nand is\n%s", before, now)
	}
}
