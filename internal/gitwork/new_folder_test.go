package gitwork

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// moveOn puts a commit on the main branch of the remote that the repo has not heard of.
func (l *lab) moveOn() string {
	l.Helper()
	other := filepath.Join(l.dir, "other")
	l.git(l.dir, "clone", "-q", l.bare, other)
	commit := l.commit(other, "news", "x\n")
	l.git(other, "push", "-q", "origin", "main")
	return commit
}

func (l *lab) newFolder() (b Begin, at string) {
	l.Helper()
	folder := filepath.Join(l.dir, "new")
	b, err := In(l.repo, "").NewFolder(l.Context(), folder, "ofam.dev/mabuchii/new")
	l.must(err)
	at = l.git(folder, "rev-parse", "HEAD")
	if b.Commit != at {
		l.Errorf("it says %s, and the folder is at %s", b.Commit, at)
	}
	return b, at
}

func TestANewFolderBeginsAtTheNewestMainOfTheRemote(t *testing.T) {
	l := newLab(t)
	l.git(l.repo, "config", "branch.autoSetupMerge", "always")
	newest := l.moveOn()
	if b, at := l.newFolder(); at != newest || b.Doubt || b.Main != "main" || !strings.Contains(b.Says, "the newest origin/main") {
		t.Errorf("at %s, not %s: %+v", at, newest, b)
	}
	if follows := l.git(l.repo, "for-each-ref", "--format=%(upstream)", "refs/heads/bright/new"); follows != "" {
		t.Errorf("the new branch follows %s", follows)
	}
}

func TestANewFolderKeepsCommitsThatAreOnlyInTheCheckout(t *testing.T) {
	l := newLab(t)
	l.moveOn()
	own := l.commit(l.repo, "own", "x\n")
	if b, at := l.newFolder(); at != own || !b.Doubt || !strings.Contains(b.Says, "It lacks 1 of origin/main") {
		t.Errorf("at %s, not %s: %+v", at, own, b)
	}
}

func TestANewFolderNeedsNoRemote(t *testing.T) {
	l := newLab(t)
	head := l.git(l.repo, "rev-parse", "HEAD")
	l.git(l.repo, "remote", "remove", "origin")
	if b, at := l.newFolder(); at != head || b.Doubt || b.Main != "" {
		t.Errorf("at %s, not %s: %+v", at, head, b)
	}
}

func TestANewFolderDoesNotWaitForARemoteThatHangs(t *testing.T) {
	l := newLab(t)
	seen := l.moveOn()
	l.git(l.repo, "fetch", "-q")
	l.git(l.repo, "config", "core.sshCommand", "sleep 60 #")
	l.git(l.repo, "remote", "set-url", "origin", "ssh://nowhere.invalid/shop")
	start := time.Now()
	b, err := In(l.repo, "").begin(t.Context(), 200*time.Millisecond)
	l.must(err)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("it waited %v", took)
	}
	if b.Commit != seen || !b.Doubt || !strings.Contains(b.Says, "as it was last seen here. The newest could not be fetched: ") {
		t.Errorf("not at %s: %+v", seen, b)
	}
}
