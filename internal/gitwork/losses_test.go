package gitwork

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/gittrack"
)

// takenApart makes a branch that moves half of a folder here and half there, and one that adds a
// file to it: git calls that a clash and names no file.
func (l *lab) takenApart() (moved string) {
	l.Helper()
	for _, f := range []string{"a", "b", "c", "d"} {
		l.commit(l.repo, "pkg/"+f, strings.Repeat(f+" line\n", 20))
	}
	l.git(l.repo, "push", "-q", "origin", "main")
	l.branch("add", "pkg/new", "new\n")
	moved = filepath.Join(l.dir, "wt-moved")
	l.git(l.repo, "worktree", "add", "-q", "-b", "moved", moved, "main")
	l.must(errors.Join(os.Mkdir(filepath.Join(moved, "x"), 0o755), os.Mkdir(filepath.Join(moved, "y"), 0o755)))
	l.git(moved, "mv", "pkg/a", "pkg/b", "x/")
	l.git(moved, "mv", "pkg/c", "pkg/d", "y/")
	l.git(moved, "commit", "-qm", "moved")
	return moved
}

func TestAClashWithoutAFileIsAClash(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	moved, r := l.takenApart(), In(l.repo, "")
	r.AskFirst(anyStart)
	const says = "directory rename split"
	clashes, err := r.CheckClash(ctx, "", []string{"moved", "add"})
	if err != nil || len(clashes) != 1 || !strings.Contains(clashes[0].Why, says) || clashes[0].Files == nil {
		t.Errorf("%+v, %v", clashes, err)
	}
	set, err := r.MergeSet(ctx, "", []string{"moved", "add"}, "", Claim{})
	if err != nil || !slices.Equal(set.Clashed, []string{"add"}) || !strings.Contains(set.Clashes[0].Why, says) || set.Clashes[0].With != "moved" {
		t.Errorf("%+v, %v", set, err)
	}
	if _, err := r.FindBreaking(ctx, "", []string{"moved", "add"}, "", "true", 0); err == nil || !strings.Contains(err.Error(), says) {
		t.Errorf("find_breaking: %v", err)
	}
	for range 2 { // the second time it is open already
		if marked, why, err := In(moved, "").BringIn(ctx, "add"); err != nil || len(marked) != 0 || !strings.Contains(why, says) {
			t.Errorf("bring_in: %v, %q, %v", marked, why, err)
		}
	}
	if l.git(moved, "rev-parse", "MERGE_HEAD") != l.git(l.repo, "rev-parse", "add") {
		t.Error("the merge is not open")
	}
}

func TestAttributesComeFromTheBase(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r, a := In(l.repo, ""), l.branch("a", "list", "1a\n2\n3\n")
	l.branch("b", "list", "1b\n2\n3\n")
	check := func(want int) {
		t.Helper()
		if clashes, err := r.CheckClash(ctx, "", []string{"a", "b"}); err != nil || len(clashes) != want {
			t.Errorf("want %d clashes, got %+v, %v", want, clashes, err)
		}
	}
	l.file(l.repo, ".gitattributes", "list merge=union\n")
	check(1)
	l.file(l.repo, ".git/info/attributes", "list merge=union\n")
	check(1)
	_, _, err := In(a, "").BringIn(ctx, "b")
	l.refused(err, ".git/info/attributes")
	if l.git(a, "status", "--porcelain") != "" || l.read(a, "list") != "1a\n2\n3\n" {
		t.Error("the folder is not as it was")
	}
	l.must(os.Remove(filepath.Join(l.repo, ".git/info/attributes")))
	l.commit(l.repo, ".gitattributes", "list merge=union\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	check(0)
}

func TestACommitHasToBeInItsBranch(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r, a, b := In(l.repo, ""), l.branch("a", "a", "a\n"), l.branch("b", "b", "b\n")
	first, second := l.git(a, "rev-parse", "HEAD"), l.git(b, "rev-parse", "HEAD")
	l.commit(a, "late", "after the review\n")
	_, err := r.MergeSet(ctx, "", []string{"a:" + second, "b:" + first}, "", Claim{})
	l.refused(err, "is not in a")
	set, err := r.MergeSet(ctx, "", []string{"a:" + first, "b:" + second}, "", Claim{})
	if err != nil || !slices.Equal(set.Commits, []string{first, second}) {
		t.Errorf("%+v, %v", set, err)
	}
}

func TestATryThatTakesTooLongBlamesNobody(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.branch("slow", "slow", "x\n")
	l.branch("bad", "bad", "x\n")
	r, command := In(l.repo, ""), "! test -e bad || exit 1; ! test -e slow || exec sleep 100"
	r.AskFirst(anyStart)
	got, err := r.FindBreaking(ctx, "", []string{"slow"}, "", command, 500*time.Millisecond)
	l.refused(err, "the try with slow took too long")
	if len(got.Breaking) != 0 || len(got.Tries) != 1 || got.Tries[0].Result != "took too long" || got.Tries[0].OK {
		t.Errorf("%+v", got)
	}
	got, err = r.FindBreaking(ctx, "", []string{"slow", "bad"}, "", command, 500*time.Millisecond)
	if err != nil || !slices.Equal(got.Breaking, []string{"bad"}) {
		t.Errorf("%+v, %v", got, err)
	}
}

// TestAFolderThatWasCutOffIsMadeAgain leaves the folder as a stop at each place leaves it.
func TestAFolderThatWasCutOffIsMadeAgain(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r, into := In(l.repo, ""), filepath.Join(l.dir, "together")
	l.branch("a", "a", "a\n")
	again := func(what string) MergedSet {
		t.Helper()
		set, err := r.MergeSet(ctx, "", []string{"a"}, into, Claim{})
		if err != nil || l.git(into, "status", "--porcelain") != "" || l.git(into, "rev-parse", "HEAD") != set.Commit {
			t.Fatalf("%s: %v", what, err)
		}
		if left, _ := filepath.Glob(filepath.Join(l.repo, ".git/bright-merge-set/*.json")); len(left) > 0 {
			t.Fatalf("%s: the intent is still there", what)
		}
		return set
	}
	plan := func(i intent) {
		t.Helper()
		m, unlock, err := r.mergeFolder(ctx, into)
		l.must(err)
		defer unlock()
		l.must(m.intend(i))
	}
	again("new")
	late := l.commit(into, "late", "only here\n")
	l.must(os.RemoveAll(into))
	if set := again("deleted by hand"); set.Kept == "" || l.git(l.repo, "rev-parse", set.Kept+"/head") != late {
		t.Errorf("the commit that was only there is not kept: %+v", set)
	}

	// The removal: moved aside, then without its .git and with a part of the files deleted.
	for _, half := range []bool{false, true} {
		stop := errors.New("stop")
		var u gittrack.Unfinished
		_, err := gittrack.Remove(ctx, gittrack.Removal{Worktree: into, Base: "main", Name: "together", Force: true, Save: func(saved gittrack.Unfinished) error {
			u = saved
			return stop
		}})
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		plan(intent{Commit: u.Head, Removing: &u})
		l.git(l.repo, "worktree", "lock", "--reason", "Bright is removing it. x", into)
		l.must(os.Rename(into, u.Aside))
		if half {
			l.must(errors.Join(os.Remove(filepath.Join(u.Aside, ".git")), os.Remove(filepath.Join(u.Aside, "a"))))
		}
		again("cut off in the removal")
	}

	// Made, but the note that it is Bright's was not written yet.
	head := l.git(into, "rev-parse", "HEAD")
	l.git(l.repo, "worktree", "remove", into)
	plan(intent{Commit: head})
	l.git(l.repo, "worktree", "add", "-q", "--detach", "--no-checkout", into, head)
	again("cut off before the note")

	// The same without an intent can be of anybody.
	other := filepath.Join(l.dir, "other")
	l.git(l.repo, "worktree", "add", "-q", "--detach", "--no-checkout", other, head)
	_, err := r.MergeSet(ctx, "", []string{"a"}, other, Claim{})
	l.refused(err, "did not make it")
}

func TestABranchInUseStays(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r := In(l.repo, "")
	main := l.git(l.repo, "rev-parse", "main")
	stays := func(name, words string) {
		t.Helper()
		v, err := r.Leavings(ctx, []string{name + ":" + main})
		if err != nil || !strings.Contains(v[0].Stays, words) {
			t.Errorf("%s: %+v, %v", name, v, err)
		}
		l.refused(r.DropBranch(ctx, name, main), words)
	}
	// Another name for a branch: git would delete the branch that it stands for.
	l.git(l.repo, "branch", "work", "main")
	l.git(l.repo, "symbolic-ref", "refs/heads/alias", "refs/heads/work")
	stays("alias", "another name for work")

	// A rebase takes along the branches in the middle of it.
	for _, name := range []string{"lower", "upper", "onto"} {
		l.git(l.repo, "branch", name, "main")
	}
	stack := filepath.Join(l.dir, "stack")
	l.git(l.repo, "worktree", "add", "-q", stack, "lower")
	l.commit(stack, "list", "1a\n2\n3\n")
	l.git(stack, "checkout", "-q", "-B", "upper")
	l.commit(stack, "upper", "x\n")
	l.git(l.repo, "checkout", "-q", "onto")
	l.commit(l.repo, "list", "1b\n2\n3\n")
	l.git(l.repo, "checkout", "-q", "main")
	_ = exec.Command("git", "-C", stack, "rebase", "-q", "--update-refs", "onto").Run()
	stays("lower", "a rebase of it is not finished")
	stays("upper", "a rebase of it is not finished")

	// git worktree list says Work where the disk makes no difference between that and work.
	if _, err := os.Stat(filepath.Join(l.repo, "LIST")); err == nil {
		odd := filepath.Join(l.dir, "odd")
		l.git(l.repo, "worktree", "add", "-q", odd, "Work")
		l.refused(r.DropBranch(ctx, "work", main), "it is open in "+odd)
	}
	if got := l.git(l.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads"); got != "alias\nlower\nmain\nonto\nupper\nwork" {
		t.Errorf("here are %q", got)
	}
}

func TestAFolderOfARunThatNobodyKnowsStays(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.branch("a", "a", "a\n")
	r, into := In(l.repo, ""), filepath.Join(l.dir, "together")
	_, err := r.MergeSet(ctx, "", []string{"a"}, into, ClaimFor("one", nil))
	l.must(err)
	unknown := ClaimFor("two", func(context.Context, string) (bool, error) { return false, errors.New("the database is locked") })
	_, err = r.MergeSet(ctx, "", []string{"a"}, into, unknown)
	l.refused(err, "the database is locked")
	_, err = r.MergeSet(ctx, "", []string{"a"}, into, Claim{})
	l.refused(err, "belongs to the run one")
}

// TestWhatARunLeftIsSavedOnceItIsOver has a run that was stopped after it wrote a file and before its commit.
func TestWhatARunLeftIsSavedOnceItIsOver(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.branch("a", "a", "a\n")
	r, into := In(l.repo, ""), filepath.Join(l.dir, "together")
	goesOn := true
	claim := func(run string) Claim {
		return ClaimFor(run, func(context.Context, string) (bool, error) { return goesOn, nil })
	}
	merge := func(run string) (MergedSet, error) { return r.MergeSet(ctx, "", []string{"a"}, into, claim(run)) }
	_, err := merge("one")
	l.must(err)
	l.file(into, "list", "half\n")
	l.file(into, "news", "new\n")
	isAsItWas := func() {
		t.Helper()
		if l.read(into, "list") != "half\n" || l.read(into, "news") != "new\n" || l.git(into, "status", "--porcelain") != "M list\n?? news" {
			t.Fatal("the folder is not as it was")
		}
	}

	_, err = merge("two")
	l.refused(err, "belongs to the run one, which has not ended")
	isAsItWas()
	_, err = merge("one") // itself, while it goes on
	l.refused(err, "not committed there")
	isAsItWas()

	goesOn = false
	l.git(l.repo, "update-ref", "refs/bright/kept", "main") // so git can write no copy below that name
	_, err = merge("two")
	l.refused(err, "no copy could be made")
	isAsItWas()
	l.git(l.repo, "update-ref", "-d", "refs/bright/kept")

	set, err := merge("two")
	l.must(err)
	if l.git(into, "status", "--porcelain") != "" || l.git(into, "rev-parse", "HEAD") != set.Commit || l.read(into, "news") != "" {
		t.Error("the folder was not made new")
	}
	if set.Kept == "" || l.git(l.repo, "show", set.Kept+"/files:list") != "half" || l.git(l.repo, "show", set.Kept+"/files:news") != "new" {
		t.Errorf("no copy has what was there: %+v", set)
	}
	if notes := strings.Join(set.Notes, "\n"); !strings.Contains(notes, "the run one is over") || !strings.Contains(notes, "list, news") || !strings.Contains(notes, set.Kept+"/files") {
		t.Errorf("the notes do not say it: %q", notes)
	}
}
