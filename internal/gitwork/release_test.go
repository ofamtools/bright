package gitwork

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestWhatIsOutAlreadyIsNothingNew: a run that was cut off after its push begins again.
func TestWhatIsOutAlreadyIsNothingNew(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r := In(l.repo, "")
	one := l.branch("one", "a", "1\n")
	branches, into := []string{"one:" + l.git(one, "rev-parse", "HEAD")}, filepath.Join(l.dir, "together")
	set, err := r.MergeSet(ctx, "", branches, into, Claim{})
	l.must(err)
	if set.Answer != "merged" {
		t.Fatalf("the first time: %+v", set)
	}
	_, err = In(into, "").Push(ctx, []string{"HEAD:main"}, "v1.0.0", "", set.Commit)
	l.must(err)
	l.git(l.repo, "worktree", "remove", "--force", one)
	l.git(l.repo, "branch", "-D", "one") // it is in all the same
	set, err = r.MergeSet(ctx, "", branches, into, Claim{})
	l.must(err)
	if set.Answer != "nothing_new" || set.Commit != set.Base || !slices.Equal(set.Merged, []string{"one"}) {
		t.Fatalf("the second time: %+v", set)
	}
}

// TestABranchThatIsGoneHoldsNobodyUp is about one that was deleted, and one that was made anew.
func TestABranchThatIsGoneHoldsNobodyUp(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r := In(l.repo, "")
	var branches []string
	for _, name := range []string{"one", "two", "three"} {
		branches = append(branches, name+":"+l.git(l.branch(name, name, "1\n"), "rev-parse", "HEAD"))
	}
	l.git(filepath.Join(l.dir, "wt-two"), "commit", "-q", "--amend", "-m", "other words")
	l.git(l.repo, "worktree", "remove", "--force", filepath.Join(l.dir, "wt-three"))
	l.git(l.repo, "branch", "-D", "three")
	into := filepath.Join(l.dir, "together")
	set, err := r.MergeSet(ctx, "", branches, into, Claim{})
	l.must(err)
	if set.Answer != "merged" || !slices.Equal(set.Merged, []string{"one"}) || !slices.Equal(set.Clashed, []string{"two", "three"}) || set.Clashes[0].Why == "" || set.Clashes[1].Why == "" {
		t.Fatalf("%+v", set)
	}
	if set, err = r.MergeSet(ctx, "", branches[1:], into, Claim{}); err != nil || set.Answer != "none" {
		t.Fatalf("none is left: %+v %v", set, err)
	}
	_, err = r.MergeSet(ctx, "", []string{"one", "tow"}, into, Claim{})
	l.refused(err, `"tow"`) // a name without a commit is a mistake of whoever wrote it
}

// TestAPushIsWhatWasTested, and it does not hang.
func TestAPushIsWhatWasTested(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	folder := l.branch("work", "a", "1\n")
	head, push := l.git(folder, "rev-parse", "HEAD"), []string{"HEAD:main"}
	l.file(folder, "a", "2\n")
	_, err := In(folder, "").Push(ctx, push, "v1.0.0", "", head)
	l.refused(err, "changed there and is in no commit: a")
	l.git(folder, "checkout", "-q", "--", "a")
	l.file(folder, "made-by-the-test", "x\n")

	hook := filepath.Join(l.repo, ".git", "hooks", "pre-push")
	l.must(os.MkdirAll(filepath.Dir(hook), 0o755))
	l.must(os.WriteFile(hook, []byte("#!/bin/sh\nsleep 60\n"), 0o755))
	slow := In(folder, "")
	slow.limit = 2 * time.Second
	_, err = slow.Push(ctx, push, "v1.0.0", "", head)
	l.refused(err, "git push: it took longer than 2s and was stopped")
	if there := l.git(l.bare, "for-each-ref", "refs/tags"); there != "" {
		t.Errorf("something went out: %s", there)
	}
	l.must(os.Remove(hook))
	_, err = In(folder, "").Push(ctx, push, "v1.0.0", "", head)
	l.must(err)
}
