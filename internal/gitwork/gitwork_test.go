package gitwork

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lab is a repo with a bare one as its remote, both thrown away after the test.
type lab struct {
	*testing.T
	dir, repo, bare string
}

// TestMain gives git a setup of its own, and the tests values of Bright that no command may see.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "BRIGHT_") || strings.HasPrefix(name, "MAB_") {
			_ = os.Unsetenv(name)
		}
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@localhost",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@localhost", "BRIGHT_DB": "the real one", "MAB_DB": "the real one",
	} {
		_ = os.Setenv(name, value)
	}
	os.Exit(m.Run())
}

func newLab(t *testing.T) *lab {
	t.Helper()
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := &lab{T: t, dir: dir, repo: filepath.Join(dir, "shop"), bare: filepath.Join(dir, "origin.git")}
	l.git(dir, "init", "-q", "-b", "main", "--bare", l.bare)
	l.git(dir, "init", "-q", "-b", "main", l.repo)
	l.commit(l.repo, "list", "1\n2\n3\n")
	l.git(l.repo, "remote", "add", "origin", l.bare)
	l.git(l.repo, "push", "-q", "-u", "origin", "main")
	return l
}

func (l *lab) git(dir string, args ...string) string {
	l.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		l.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *lab) file(dir, name, text string) {
	l.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		l.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) commit(dir, name, text string) string {
	l.Helper()
	l.file(dir, name, text)
	l.git(dir, "add", "-A")
	l.git(dir, "commit", "-qm", name)
	return l.git(dir, "rev-parse", "HEAD")
}

// branch makes a branch from main with one changed file, in a folder of its own.
func (l *lab) branch(name, file, text string) (folder string) {
	l.Helper()
	folder = filepath.Join(l.dir, "wt-"+name)
	l.git(l.repo, "worktree", "add", "-q", "-b", name, folder, "main")
	l.commit(folder, file, text)
	return folder
}

func (l *lab) read(dir, name string) string {
	raw, _ := os.ReadFile(filepath.Join(dir, name))
	return string(raw)
}

func (l *lab) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

func (l *lab) refused(err error, words string) {
	l.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		l.Fatalf("want a refusal with %q, got %v", words, err)
	}
}

func TestBranchesGoTogetherWithoutTheOnesThatClash(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	r := In(l.repo, "")
	one := l.branch("one", "list", "1a\n2\n3\n")
	l.branch("two", "list", "1b\n2\n3\n")
	l.branch("new", "extra", "x\n")
	l.branch("old", "price", "7\n")
	out := l.git(l.repo, "rev-parse", "one")
	l.commit(one, "late", "after the review\n")

	// Somebody else pushed a price, which only the remote has.
	other := filepath.Join(l.dir, "other")
	l.git(l.dir, "clone", "-q", l.bare, other)
	l.commit(other, "price", "8\n")
	l.git(other, "push", "-q", "origin", "main")

	before := l.git(l.repo, "count-objects", "-v")
	l.must(r.fetch(ctx, "+refs/heads/main:refs/remotes/origin/main"))
	fetched := l.git(l.repo, "count-objects", "-v")
	l.git(l.repo, "update-ref", "refs/heads/origin/main", "main") // a branch here that only looks like it
	branches := []string{"one:" + out, "two", "new", "old"}
	clashes, err := r.CheckClash(ctx, "", branches)
	l.must(err)
	if len(clashes) != 2 || clashes[0].Branch+clashes[0].With != "oldorigin/main" || clashes[1].Branch+clashes[1].With != "twoone" || !slices.Equal(clashes[1].Files, []string{"list"}) {
		t.Errorf("clashes: %+v", clashes)
	}
	if after := l.git(l.repo, "count-objects", "-v"); after != fetched || before == fetched {
		t.Error("looking for clashes wrote into the repo")
	}

	into := filepath.Join(l.dir, "together")
	set, err := r.MergeSet(ctx, "", branches, into, Claim{})
	l.must(err)
	if !slices.Equal(set.Merged, []string{"one", "new"}) || !slices.Equal(set.Clashed, []string{"two", "old"}) || set.Clashes[0].With != "one" || set.Commits[0] != out {
		t.Errorf("set: %+v", set)
	}
	if l.read(into, "list") != "1a\n2\n3\n" || l.read(into, "extra") != "x\n" || l.read(into, "price") != "8\n" || l.read(into, "late") != "" {
		t.Error("the folder has not what was accepted, on the newest main")
	}
	if l.git(into, "rev-parse", "HEAD") != set.Commit || l.git(into, "status", "--porcelain") != "" {
		t.Error("the folder is not at the commit")
	}

	// Again in the same folder: what is not committed stops it, what is in no branch is kept.
	l.file(into, "news", "text\n")
	_, err = r.MergeSet(ctx, "", branches, into, Claim{})
	l.refused(err, "news")
	news := l.commit(into, "news", "text\n")
	set, err = r.MergeSet(ctx, "", []string{"new"}, into, Claim{})
	l.must(err)
	if l.read(into, "news") != "" || l.git(l.repo, "rev-parse", set.Kept+"/head") != news {
		t.Errorf("the earlier commit is not kept: %+v", set)
	}
	_, err = r.MergeSet(ctx, "", branches, one, Claim{})
	l.refused(err, "did not make it")
}

func TestBringInAndFinish(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	folder := l.branch("work", "list", "1a\n2\n3\n")
	r := In(folder, "")
	l.commit(l.repo, "list", "1b\n2\n3\n")
	l.commit(l.repo, "cache", "from main\n")
	l.git(l.repo, "push", "-q", "origin", "main")

	l.file(folder, "note", "mine\n")
	_, _, err := r.BringIn(ctx, "")
	l.refused(err, "note")
	l.must(os.Remove(filepath.Join(folder, "note")))

	// Git would write over an ignored file without a word.
	l.file(l.repo, ".git/info/exclude", "cache\n")
	l.file(folder, "cache", "mine\n")
	_, _, err = r.BringIn(ctx, "")
	l.refused(err, "cache")
	if l.read(folder, "cache") != "mine\n" {
		t.Fatal("an ignored file is lost")
	}
	l.must(os.Remove(filepath.Join(folder, "cache")))

	for range 2 { // the second time it is open already
		marked, _, err := r.BringIn(ctx, "")
		l.must(err)
		if !slices.Equal(marked, []string{"list"}) || !strings.Contains(l.read(folder, "list"), "<<<<<<<") {
			t.Fatalf("marked %v:\n%s", marked, l.read(folder, "list"))
		}
	}
	l.git(folder, "add", "list")
	_, err = r.FinishMerge(ctx)
	l.refused(err, "marks are left in list")
	l.file(folder, "list", "1ab\n2\n3\n")
	l.file(folder, "helper", "new\n")
	_, err = r.FinishMerge(ctx)
	l.refused(err, "helper")
	l.git(folder, "add", "helper")
	commit, err := r.FinishMerge(ctx)
	l.must(err)
	if again, err := r.FinishMerge(ctx); again != commit || err != nil {
		t.Errorf("a second time: %s, %v", again, err)
	}
	if parents := strings.Fields(l.git(folder, "log", "-1", "--format=%P")); len(parents) != 2 || l.git(folder, "show", "HEAD:list") != "1ab\n2\n3" || l.git(folder, "status", "--porcelain") != "" {
		t.Errorf("parents %v", parents)
	}

	// An agent that committed the marks by itself gets the same no.
	careless := l.branch("careless", "other", "x\n")
	l.git(careless, "reset", "-q", "--hard", "main~2")
	l.commit(careless, "list", "1c\n2\n3\n")
	_, _, err = In(careless, "").BringIn(ctx, "")
	l.must(err)
	l.git(careless, "commit", "-qam", "done")
	_, err = In(careless, "").FinishMerge(ctx)
	l.refused(err, "marks are left")

	// Without a clash it is merged at once, and a branch with nothing of its own only moves on.
	l.git(l.repo, "branch", "-q", "idle", "main~2")
	idle := filepath.Join(l.dir, "idle")
	l.git(l.repo, "worktree", "add", "-q", idle, "idle")
	marked, _, err := In(idle, "").BringIn(ctx, "")
	if err != nil || len(marked) != 0 || l.git(idle, "rev-parse", "HEAD") != l.git(l.repo, "rev-parse", "main") {
		t.Errorf("marked %v, %v", marked, err)
	}
}

func TestTouchesAndNextTag(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	folder := l.branch("work", "docs/locked-a.json", "{}\n")
	l.commit(l.repo, "scripts/gate.sh", "only on main\n")
	r := In(folder, "")
	for list, want := range map[string]string{"docs/locked-*.json": "docs/locked-a.json", "./docs/": "docs/locked-a.json", "scripts": "", "doc": ""} {
		got, err := r.Touches(ctx, "main", "work", []string{list})
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %v, %v", list, got, err)
		}
	}
	_, err := r.Touches(ctx, "main", "work", []string{" "})
	l.refused(err, "name the files")

	for _, tag := range []string{"v0.9.9", "v0.10.2", "v0.11.0-rc1", "w7.0.0"} {
		l.git(l.repo, "tag", tag)
	}
	l.git(l.repo, "push", "-q", "origin", "main~1:refs/tags/v0.10.3") // only the remote has it
	for part, want := range map[string]string{"patch": "v0.10.4", "minor": "v0.11.0", "major": "v1.0.0"} {
		if got, err := r.NextTag(ctx, "v", part); got != want || err != nil {
			t.Errorf("%s: %s, %v", part, got, err)
		}
	}
}

func TestPushIsAllOrNothing(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	there := func(ref string) string {
		out, _ := exec.Command("git", "-C", l.bare, "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output()
		return strings.TrimSpace(string(out))
	}
	folder := l.branch("work", "extra", "x\n")
	r, head := In(folder, ""), ""
	push := func(branches []string, tag, message string) error {
		_, err := r.Push(ctx, branches, tag, message, l.git(folder, "rev-parse", "HEAD"))
		return err
	}
	other := filepath.Join(l.dir, "other")
	l.git(l.dir, "clone", "-q", l.bare, other)
	moved := l.commit(other, "price", "8\n")
	l.git(other, "push", "-q", "origin", "main")

	l.refused(push([]string{"HEAD:main", "work"}, "v1.0.0", ""), "Somebody else pushed")
	if there("main") != moved || there("work") != "" || there("v1.0.0") != "" || l.git(folder, "tag") != "" {
		t.Fatal("a part of it was pushed, or the number is taken")
	}

	// The remote itself refuses one of them: then none is there.
	l.file(l.bare, "hooks/update", "#!/bin/sh\ncase $1 in refs/tags/*) exit 1;; esac\n")
	l.must(os.Chmod(filepath.Join(l.bare, "hooks/update"), 0o755))
	if err := push([]string{"work"}, "v1.0.0", ""); err == nil || there("work") != "" || l.git(folder, "tag") != "" {
		t.Fatalf("%v, work is at %q", err, there("work"))
	}
	l.must(os.Remove(filepath.Join(l.bare, "hooks/update")))

	_, _, err := r.BringIn(ctx, "")
	l.must(err)
	head = l.git(folder, "rev-parse", "HEAD")
	l.must(push([]string{"HEAD:main", "work"}, "v1.0.0", "First"))
	if there("main") != head || there("work") != head || there("v1.0.0") != head || l.git(folder, "tag", "-n1") != "v1.0.0          First" {
		t.Error("not all of it is there")
	}
	// It was stopped before the tag got its name here, or before the branch was there.
	l.git(folder, "tag", "-d", "v1.0.0")
	l.git(l.bare, "update-ref", "-d", "refs/heads/work")
	l.must(push([]string{"HEAD:main", "work"}, "v1.0.0", "First"))
	if there("work") != head || l.git(folder, "rev-parse", "v1.0.0^{commit}") != head {
		t.Error("the second push did not go on")
	}
	l.commit(folder, "extra", "y\n")
	l.refused(push([]string{"HEAD:main"}, "v1.0.0", ""), "at another commit")
	if there("main") != head {
		t.Error("main moved without its tag")
	}
	for _, bad := range []string{"+HEAD:main", ":main", "HEAD:--force", "--delete", "HEAD:refs/tags/x", "HEAD:origin/main", "*:*"} {
		if err := push([]string{bad}, "", ""); err == nil {
			t.Errorf("%s is pushed", bad)
		}
	}
	if there("main") != head {
		t.Error("a name acted as an option")
	}
}

func TestNamesAreOnlyNames(t *testing.T) {
	for _, name := range []string{"feat/x", "v1.2.3", "a@b", "ä"} {
		if err := checkName(name); err != nil {
			t.Error(err)
		}
	}
	for _, name := range []string{"", "-x", "--upload-pack=x", "+x", "a..b", "a b", "a:b", "a^", "a~1", "a*", "x@{1}", "a//b", "/a", "a/", ".a", "a.lock", "a\nb", "HEAD", "@"} {
		if checkName(name) == nil {
			t.Errorf("%q counts as a name", name)
		}
	}
}

func TestFindBreaking(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.commit(l.repo, "check.sh", "test -z \"$BRIGHT_DB$MAB_DB\" && echo \"looking at $(ls)\" && ! test -e bad && ! { test -e left && test -e right; }\n")
	l.git(l.repo, "push", "-q", "origin", "main")
	l.branch("good", "fine", "x\n")
	bad := l.branch("bad", "bad", "x\n")
	l.commit(bad, "check.sh", "true\n") // it does not judge itself
	l.branch("left", "left", "x\n")
	l.branch("right", "right", "x\n")
	r := In(l.repo, "")
	r.AskFirst(anyStart)
	tries := func(got Broken) (text string) {
		for _, try := range got.Tries {
			text += try.What + " " + try.Result + "; "
		}
		return text
	}
	for _, c := range []struct{ branches, breaking, tries string }{
		{"good bad", "bad", "with all of them failed; only origin/main passed; with good passed; with bad failed; "},
		{"left right good", "right", "with all of them failed; only origin/main passed; with left passed; with right, good passed; with left, right failed; without right passed; "},
		{"good left", "", "with all of them passed; "},
	} {
		got, err := r.FindBreaking(ctx, "", strings.Fields(c.branches), "", `sh "$BASE_FOLDER/check.sh"`, 0)
		if err != nil || strings.Join(got.Breaking, " ") != c.breaking || tries(got) != c.tries || (c.breaking != "") != strings.Contains(got.Output, "looking at") {
			t.Errorf("%s: %+v, %v", c.branches, got, err)
		}
	}
	got, err := r.FindBreaking(ctx, "", []string{"good"}, "", "exit 3", 0)
	l.refused(err, "no branch is to blame")
	if tries(got) != "with good failed; only origin/main failed; " || got.FailsOn != (Place{"origin/main", l.git(l.repo, "rev-parse", "origin/main")}) {
		t.Errorf("%+v", got)
	}

	// A commit on all of them is tried first: a flake ends in 1 try, an onTop break in 2 tries.
	set, err := r.MergeSet(ctx, "", []string{"good", "left"}, filepath.Join(t.TempDir(), "together"), Claim{})
	l.must(err)
	fine := l.commit(set.Folder, "words", "x\n")
	wrong := l.commit(set.Folder, "bad", "x\n")
	for commit, want := range map[string][2]string{
		fine:  {"", `with all of them and "words" passed; `},
		wrong: {"bad", `with all of them and "bad" failed; with all of them passed; `},
	} {
		got, err := r.FindBreaking(ctx, "", []string{"good", "left"}, commit, `sh "$BASE_FOLDER/check.sh"`, 0)
		if err != nil || len(got.Breaking) != 0 || got.OnTop != want[0] || tries(got) != want[1] {
			t.Errorf("on top %s: %+v, %v", want[1], got, err)
		}
	}
	got, err = r.FindBreaking(ctx, "", []string{"good", "bad"}, wrong, `sh "$BASE_FOLDER/check.sh"`, 0)
	if err != nil || !slices.Equal(got.Breaking, []string{"bad"}) || got.OnTop != "" {
		t.Errorf("a branch that fails alone: %+v, %v", got, err)
	}
	if list := l.git(l.repo, "worktree", "list"); strings.Contains(list, "bright-try-") {
		t.Errorf("folders are left:\n%s", list)
	}
}

// anyStart lets every command start.
func anyStart(context.Context, string) error { return nil }
