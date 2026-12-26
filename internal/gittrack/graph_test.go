package gittrack

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"bright/internal/domain"
)

// graphLab has a branch that parted from main, which both have moved on since.
func graphLab(t *testing.T) (l *lab, wt string) {
	l = newLab(t)
	l.commit(l.repo, "a", "two")
	l.git(l.repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	wt = l.worktree("feat")
	l.commit(wt, "b", "one")
	l.commit(wt, "b", "two")
	l.git(l.repo, "tag", "-am", "first", "v1")
	l.commit(l.repo, "c", "one")
	l.git(wt, "merge", "-q", "--no-ff", "-m", "merge main", "main")
	l.commit(wt, "b", "three")
	l.commit(l.repo, "c", "two")
	if _, err := l.rec.Sync(t.Context(), Request{Dir: l.repo, Track: true, Force: true}); err != nil {
		t.Fatal(err)
	}
	return l, wt
}

// The graph must say what git says.
func TestGraphAnswersLikeGit(t *testing.T) {
	l, wt := graphLab(t)
	graphs := NewGraphs(l.st, nil)
	defer graphs.Close()
	g, err := graphs.Read(t.Context(), RepoID(l.repo))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"main", "origin/main", "feat", "v1", l.git(wt, "rev-parse", "--short", "feat~2")}
	for _, a := range names {
		for _, b := range names {
			from, err1 := g.Resolve(a, wt)
			to, err2 := g.Resolve(b, wt)
			if err1 != nil || err2 != nil {
				t.Fatal(err1, err2)
			}
			r := g.Range(from, to)
			if want := l.git(l.repo, "rev-list", "--count", a+".."+b); strconv.Itoa(len(r.Commits)) != want {
				t.Errorf("%s..%s has %d commits, git says %s", a, b, len(r.Commits), want)
			}
			if want := l.git(l.repo, "merge-base", a, b); g.Commit(r.Base).Hash != want {
				t.Errorf("%s and %s parted at %s, git says %s", a, b, g.Commit(r.Base).Hash, want)
			}
		}
	}
	head, _ := g.Resolve("HEAD", filepath.Join(wt, "some", "folder"))
	if c := g.Commit(head); c.Hash != l.git(wt, "rev-parse", "HEAD") || !c.OnlyHere || c.Subject != "b three" || c.Author != "t" {
		t.Errorf("HEAD of the worktree is %+v", c)
	}
	if at, _ := g.Resolve("origin/main", ""); g.Commit(at).OnlyHere {
		t.Error("a commit that origin has is called only here")
	}
}

// Asking again costs no log. A branch that moves is read again, by itself where a page is open.
func TestGraphsFollowTheRepo(t *testing.T) {
	l, wt := graphLab(t)
	id := RepoID(l.repo)
	news := make(chan string, 20)
	graphs := NewGraphs(l.st, func(repo string) { news <- repo })
	graphs.Watch()
	defer graphs.Close()
	wait := func(what string, ok func(g *domain.CommitGraph) bool) {
		t.Helper()
		for limit := time.After(10 * time.Second); ; {
			if g, err := graphs.Have(id); err != nil {
				t.Fatal(err)
			} else if g != nil && ok(g) {
				return
			}
			select {
			case <-news:
			case <-limit:
				t.Fatalf("no news: %s", what)
			}
		}
	}
	if g, _ := graphs.Have(id); g != nil {
		t.Fatal("the first look waited for git")
	}
	wait("first read", func(*domain.CommitGraph) bool { return true })
	for range 3 {
		if _, err := graphs.Read(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if n := graphs.Reads(); n != 1 {
		t.Errorf("nothing moved, but the commits were read %d times", n)
	}

	tracker := NewTracker(l.st, func(string) string { return "" }, func(err error) { t.Error(err) })
	tracker.Start(nil)
	defer tracker.Stop()
	l.commit(wt, "b", "four")
	tracker.Command(Command{Name: "commit", Argv: []string{"commit"}, Dir: wt})
	hash := l.git(wt, "rev-parse", "HEAD")
	wait("a commit", func(g *domain.CommitGraph) bool { return g.Find(hash) >= 0 })

	// A fetch changes no worktree. Only the repo says that something moved.
	l.git(l.repo, "update-ref", "refs/remotes/origin/new", "main")
	tracker.Command(Command{Name: "fetch", Argv: []string{"fetch"}, Dir: l.repo})
	wait("a fetch", func(g *domain.CommitGraph) bool { _, ok := g.Branch("origin/new"); return ok })
}
