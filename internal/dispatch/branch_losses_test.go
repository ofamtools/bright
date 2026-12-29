package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func (l *branchLab) put(path, text string) {
	l.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		l.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		l.Fatal(err)
	}
}

func (l *branchLab) refused(action string, args map[string]any, words string) {
	l.Helper()
	if args["path"] == nil {
		args["path"] = l.repo
	}
	if res, err := l.d.Execute(l.Context(), action, args); err == nil || !strings.Contains(err.Error(), words) {
		l.Errorf("%s: want a refusal with %q, got %v, %s", action, words, err, res.Message)
	}
}

// wentOut puts these branches on main of the remote.
func (l *branchLab) wentOut(names ...string) map[string]any {
	l.Helper()
	set, message := l.do("branch.merge_set", map[string]any{"branches": names})
	if len(set["merged"].([]string)) != len(names) {
		l.Fatal(message)
	}
	l.do("branch.push", map[string]any{"path": set["folder"], "branches": "HEAD:main", "commit": set["commit"]})
	return set
}

func (l *branchLab) heads() string {
	return l.git(l.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads")
}

func TestOnlyWhatWasTestedGoesOut(t *testing.T) {
	l := newBranchLab(t)
	for _, name := range []string{"a", "b"} {
		l.commit(l.branch(name), name)
	}
	for _, id := range []string{"one", "two"} {
		if _, err := l.st.Create(t.Context(), "run", id, map[string]any{"title": id, "status": "running"}); err != nil {
			t.Fatal(err)
		}
	}
	into, before := filepath.Join(l.dir, "together"), l.git(l.bare, "rev-parse", "main")
	first, _ := l.do("branch.merge_set", map[string]any{"branches": "a", "into": into, "runId": "one"})
	second := map[string]any{"branches": "b", "into": into, "runId": "two"}
	l.refused("branch.merge_set", second, "belongs to the run one")
	_, message := l.do("worktree.cleanup_merged", map[string]any{"branches": "zz", "folder": into, "runId": "two"})
	if _, err := os.Stat(into); err != nil || !strings.Contains(message, "belongs to the run one") {
		t.Errorf("%v, %s", err, message)
	}
	if _, err := l.st.SetProperty(t.Context(), domain.Ref{Kind: "run", ID: "one"}, "status", "failed"); err != nil {
		t.Fatal(err)
	}
	l.do("branch.merge_set", second)

	push := map[string]any{"path": into, "branches": "HEAD:main", "tag": "v1.0.0"}
	l.refused("branch.push", push, "which commit is to go out")
	push["commit"] = first["commit"]
	l.refused("branch.push", push, "is to go out. Somebody put something else there")
	if l.git(l.bare, "rev-parse", "main") != before || l.git(l.bare, "tag") != "" {
		t.Error("something went out")
	}
}

func TestABranchOrFolderInDoubtStays(t *testing.T) {
	l := newBranchLab(t)
	l.put(filepath.Join(l.repo, ".git/info/exclude"), ".env\nresults/\nnode_modules/\n")
	folders := map[string]string{}
	names := []string{"rebasing", "bisecting", "away", "feat", "secret", "twice"}
	for _, name := range names {
		folders[name] = l.branch(name)
		l.commit(folders[name], name)
	}
	other := l.branch("other")
	l.put(filepath.Join(other, "rebasing"), "of the other\n")
	l.commit(other, "rebasing2")
	set := l.wentOut(names...)
	l.git(l.repo, "fetch", "-q")
	// Main here is at a commit that is on main, so that only its name speaks for it.
	pin := l.git(l.repo, "rev-parse", "main")
	branches, commits := append([]string{}, set["merged"].([]string)...), append([]string{}, set["commits"].([]string)...)

	_ = l.tryGit(folders["rebasing"], "rebase", "other") // it stops at the clash
	l.git(folders["bisecting"], "bisect", "start")
	l.git(folders["bisecting"], "checkout", "-q", "--detach")
	l.put(filepath.Join(folders["away"], "away"), "not saved\n")
	if err := os.Rename(folders["away"], folders["away"]+"-off"); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "worktree", "add", "-q", "-f", filepath.Join(l.dir, "second"), "twice")
	l.put(filepath.Join(folders["secret"], ".env"), "KEY=the only one\n")
	l.put(filepath.Join(folders["secret"], "results/report.md"), "hours of work\n")
	l.put(filepath.Join(folders["secret"], "node_modules/x/x.js"), "x\n")
	branches, commits = append(branches, "Main", "Feat"), append(commits, pin, commits[3])

	got, message := l.do("worktree.cleanup_merged", map[string]any{"branches": branches, "commits": commits, "folder": set["folder"]})
	for _, want := range []string{
		"rebasing stays: a rebase of it is not finished", "bisecting stays: a bisect of it is not finished", "away stays: its folder", "is not there now",
		"twice stays: it is open in more than one folder", "Main stays: it is the main branch", "Removed: feat, secret",
	} {
		if !strings.Contains(message, want) {
			t.Errorf("no %q in:\n%s", want, strings.ReplaceAll(message, ". ", ".\n"))
		}
	}
	if l.heads() != "away\nbisecting\nmain\nother\nrebasing\ntwice" {
		t.Errorf("here are %q", l.heads())
	}

	// What git ignores is in a copy that only the user can read, and the answer says where.
	notes := strings.Join(got["notes"].([]string), "\n")
	_, rest, _ := strings.Cut(notes, "a copy of what git ignores is in ")
	place, rest, _ := strings.Cut(rest, " for 7 days: ")
	if !strings.HasPrefix(rest, ".env, results/report.md") {
		t.Fatalf("notes: %s", notes)
	}
	for name, text := range map[string]string{".env": "KEY=the only one\n", "results/report.md": "hours of work\n"} {
		raw, err := os.ReadFile(filepath.Join(place, name))
		fi, serr := os.Stat(filepath.Join(place, name))
		if err != nil || serr != nil || string(raw) != text || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %q, %v, %v", name, raw, err, fi)
		}
	}
	if fi, err := os.Stat(place); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the folder of the copy: %v, %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(place, "node_modules")); err == nil {
		t.Error("what can be made again is copied too")
	}
}

func TestTheNameOfABranchIsTakenAsWritten(t *testing.T) {
	l := newBranchLab(t)
	folder := l.branch("feat")
	l.commit(folder, "feat")
	set := l.wentOut("feat")
	l.put(filepath.Join(folder, "open"), "not saved\n")
	_, message := l.do("worktree.cleanup_merged", map[string]any{"branches": "Feat", "commits": set["commits"]})
	if l.heads() != "feat\nmain" || !strings.Contains(message, "here it is written feat") {
		t.Errorf("%q, %s", l.heads(), message)
	}
}

func TestEmptyCommitsAreNotTheNewest(t *testing.T) {
	l := newBranchLab(t)
	l.commit(l.branch("a"), "a")
	for _, empty := range []any{"", ",", []any{}} {
		l.refused("branch.merge_set", map[string]any{"branches": "a", "commits": empty}, "commits is given and empty")
	}
	l.do("branch.check_clash", map[string]any{"branches": "a"})
}

func (l *branchLab) tryGit(dir string, args ...string) error {
	_, err := runGit(dir, args...)
	return err
}

// TestARunGoesOnWithTheFolderOfTheOneThatWasCutOff has the earlier run still at work by its status: the
// database was busy when the restart wanted to write down that it ended.
func TestARunGoesOnWithTheFolderOfTheOneThatWasCutOff(t *testing.T) {
	l := newBranchLab(t)
	l.commit(l.branch("a"), "a")
	for id, props := range map[string]map[string]any{
		"one": {"title": "one", "status": "running", "goesOnAs": "two"}, "two": {"title": "two", "status": "running", "goesOnFrom": "one"},
		"three": {"title": "three", "status": "running"},
	} {
		if _, err := l.st.Create(t.Context(), "run", id, props); err != nil {
			t.Fatal(err)
		}
	}
	into := filepath.Join(l.dir, "together")
	merge := func(run string) map[string]any {
		return map[string]any{"branches": "a", "into": into, "runId": run}
	}
	l.do("branch.merge_set", merge("one"))
	l.put(filepath.Join(into, "news"), "new\n")
	l.refused("branch.merge_set", merge("three"), "belongs to the run one")
	done, message := l.do("branch.merge_set", merge("two"))
	kept, _ := done["kept"].(string)
	if kept == "" || !strings.Contains(message, kept) || l.git(l.repo, "show", kept+"/files:news") != "new" {
		t.Errorf("%s: %+v", message, done)
	}
}
