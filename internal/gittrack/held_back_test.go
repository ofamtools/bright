package gittrack

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// No branch moves when the files that are in the way go, and still the next look sees it.
func TestWhatKeepsTheMainFolderBackIsLookedAtAgain(t *testing.T) {
	l := newLab(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	l.git(l.repo, "init", "-q", "--bare", "-b", "main", bare)
	l.git(l.repo, "remote", "add", "origin", bare)
	l.commit(l.repo, "news", "1\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	l.git(l.repo, "reset", "-q", "--hard", "HEAD^")
	draft := filepath.Join(l.repo, "news")
	if err := os.WriteFile(draft, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.sync()
	stands := func(behind int, why string) {
		t.Helper()
		wt := l.get("worktree", WorktreeID(canonical(l.repo)))
		if wt.IntProp("behind") != behind || wt.StringProp("notMovedOn") != why {
			t.Fatalf("%d behind, %q", wt.IntProp("behind"), wt.StringProp("notMovedOn"))
		}
	}
	stands(1, "1 unsaved file")

	// The record of an earlier main folder stays, and says nothing about this one. It is the older one.
	now := l.get("worktree", WorktreeID(canonical(l.repo)))
	l.create("worktree", "wt-earlier", map[string]any{"repoId": now.StringProp("repoId"), "path": filepath.Join(l.dir, "earlier"), "mainCheckout": true, "status": "removed"})
	l.set("worktree", now.ID, "title", now.Title()+" now")

	common, err := commonDir(t.Context(), l.repo)
	if err != nil {
		t.Fatal(err)
	}
	print, err := fingerprint(t.Context(), common)
	if err != nil {
		t.Fatal(err)
	}
	w := &worker{store: l.st, rec: NewReconciler(l.st), waiting: map[string]*visit{}, lastRun: map[string]time.Time{}, common: map[string]string{}, seen: map[string]paneState{}, prints: map[string]string{common: print}}
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	look := func() int {
		w.checkKnown(t.Context(), false)
		n := len(w.waiting)
		time.Sleep(settleGap)
		w.runDue(t.Context())
		return n
	}
	if look() != 1 {
		t.Fatal("it was not looked at")
	}
	stands(1, "")
	if look() != 0 {
		t.Error("it is still looked at each time, with nothing in the way")
	}
}
