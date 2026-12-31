package dispatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type branchLab struct {
	*testing.T
	d               *Dispatcher
	st              *store.Store
	dir, repo, bare string
}

func newBranchLab(t *testing.T) *branchLab {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "MABUCHII_") || strings.HasPrefix(name, "MAB_") || strings.HasPrefix(name, "BRIGHT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@localhost",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@localhost",
	} {
		t.Setenv(name, value)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: store.GitIgnoreSetting}, "value", "!"+dir); err != nil {
		t.Fatal(err)
	}
	l := &branchLab{T: t, st: st, d: New(st, catalog.NewDefault(), nil, nil), dir: dir, repo: filepath.Join(dir, "shop"), bare: filepath.Join(dir, "origin.git")}
	l.git(dir, "init", "-q", "-b", "main", "--bare", l.bare)
	l.git(dir, "init", "-q", "-b", "main", l.repo)
	l.commit(l.repo, "list")
	l.git(l.repo, "remote", "add", "origin", l.bare)
	l.git(l.repo, "push", "-q", "origin", "main")
	return l
}

func (l *branchLab) git(dir string, args ...string) string {
	l.Helper()
	out, err := runGit(dir, args...)
	if err != nil {
		l.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func runGit(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (l *branchLab) commit(dir, file string) string {
	l.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
		l.Fatal(err)
	}
	l.git(dir, "add", "-A")
	l.git(dir, "commit", "-qm", file)
	return l.git(dir, "rev-parse", "HEAD")
}

func (l *branchLab) branch(name string) (folder string) {
	l.Helper()
	folder = filepath.Join(l.dir, "wt-"+name)
	l.git(l.repo, "worktree", "add", "-q", "-b", name, folder, "main")
	return folder
}

func (l *branchLab) do(action string, args map[string]any) (map[string]any, string) {
	l.Helper()
	if args["path"] == nil {
		args["path"] = l.repo
	}
	res, err := l.d.Execute(l.Context(), action, args)
	if err != nil {
		l.Fatalf("%s: %v", action, err)
	}
	return res.Data.(map[string]any), res.Message
}

// TestBranchesThatWentOutAreRemoved goes the whole way: together, pushed from that folder while the
// main one stays behind, and then each branch goes or stays.
func TestBranchesThatWentOutAreRemoved(t *testing.T) {
	l := newBranchLab(t)
	names := []string{"done", "open", "later", "edited"}
	folders := map[string]string{}
	for _, name := range names {
		folders[name] = l.branch(name)
		l.commit(folders[name], name)
	}
	l.git(l.repo, "push", "-q", "origin", "done", "open")
	l.branch("begun") // by an agent that has just started
	set, _ := l.do("branch.merge_set", map[string]any{"branches": names})
	for _, field := range []string{"folder", "commit", "base", "merged", "commits", "clashed", "clashes", "kept"} {
		if _, ok := set[field]; !ok {
			t.Errorf("merge_set gives back no %s", field)
		}
	}
	l.do("branch.push", map[string]any{"path": set["folder"], "branches": "HEAD:main", "commit": set["commit"], "tag": "v0.0.1"})

	l.commit(folders["later"], "after")
	if err := os.WriteFile(filepath.Join(folders["edited"], "edited"), []byte("more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.st.Create(t.Context(), "pane", "p", map[string]any{"title": "Writer", "harness": "claude", "runStatus": "idle", "cwd": folders["open"]}); err != nil {
		t.Fatal(err)
	}
	there := func() string { return l.git(l.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads") }
	onRemote := func() string { return l.git(l.bare, "for-each-ref", "--format=%(refname:short)", "refs/heads") }
	args := map[string]any{"branches": set["merged"], "commits": set["commits"], "folder": set["folder"]}
	got, message := l.do("worktree.cleanup_merged", args)
	if !slices.Equal(got["removed"].([]string), []string{"done"}) || len(got["stayed"].([]stayed)) != 3 {
		t.Errorf("%s", message)
	}
	for _, want := range []string{"open stays: the pane Writer is still open", "later stays: it has newer commits", "edited stays: nothing is removed"} {
		if !strings.Contains(message, want) {
			t.Errorf("no %q in %s", want, message)
		}
	}
	if there() != "begun\nedited\nlater\nmain\nopen" || onRemote() != "main\nopen" {
		t.Errorf("here %q, there %q", there(), onRemote())
	}
	for folder, want := range map[string]bool{folders["done"]: false, folders["open"]: true, folders["edited"]: true, set["folder"].(string): false} {
		if _, err := os.Stat(folder); (err == nil) != want {
			t.Errorf("%s is there: %v", folder, !want)
		}
	}

	// Later the pane is closed, and somebody began something new with an old name.
	if _, err := l.st.SetProperty(t.Context(), domain.Ref{Kind: "pane", ID: "p"}, "runStatus", "exited"); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "branch", "done", "origin/main")
	got, message = l.do("worktree.cleanup_merged", args)
	if !slices.Equal(got["removed"].([]string), []string{"open"}) || onRemote() != "main" || there() != "begun\ndone\nedited\nlater\nmain" {
		t.Errorf("%s\nhere %q, there %q", message, there(), onRemote())
	}
	if _, message = l.do("worktree.cleanup_merged", map[string]any{"branches": "done,open,main"}); there() != "begun\ndone\nedited\nlater\nmain" || !strings.Contains(message, "Gone before: open") {
		t.Errorf("without the commits: %s", message)
	}
}

func TestBringInWaitsForWhoIsThere(t *testing.T) {
	l := newBranchLab(t)
	folder := l.branch("work")
	l.commit(folder, "work")
	head := l.commit(l.repo, "news")
	l.git(l.repo, "push", "-q", "origin", "main")
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"pane", "agent", map[string]any{"title": "Writer", "harness": "claude", "runStatus": "idle", "cwd": folder}},
		{"pane", "person", map[string]any{"title": "My shell", "harness": "shell", "runStatus": "idle", "cwd": folder}},
		{"turn", "turn", map[string]any{"paneId": "agent", "status": "working"}},
	} {
		if _, err := l.st.Create(t.Context(), r.kind, r.id, r.props); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(who string) {
		t.Helper()
		if _, err := l.d.Execute(t.Context(), "branch.bring_in", map[string]any{"path": folder}); err == nil || !strings.Contains(err.Error(), who) {
			t.Fatalf("%s is there: %v", who, err)
		}
	}
	set := func(kind, id, prop, value string) {
		t.Helper()
		if _, err := l.st.SetProperty(t.Context(), domain.Ref{Kind: kind, ID: id}, prop, value); err != nil {
			t.Fatal(err)
		}
	}
	set("turn", "turn", "status", "done")
	refused("My shell")
	set("pane", "person", "runStatus", "exited")
	set("turn", "turn", "status", "working")
	refused("Writer")
	set("turn", "turn", "status", "done")
	got, _ := l.do("branch.bring_in", map[string]any{"path": folder})
	if got["answer"] != "clean" || len(got["marked"].([]string)) != 0 || !strings.Contains(l.git(folder, "log", "-1", "--format=%P"), head) {
		t.Errorf("%v", got)
	}
}

// TestWhatIsOnTopGetsTheBlame: the step that made that commit is told what failed.
func TestWhatIsOnTopGetsTheBlame(t *testing.T) {
	l := newBranchLab(t)
	l.commit(l.branch("a"), "a")
	top := l.commit(l.branch("words"), "words")
	args := map[string]any{"branches": "a", "command": "echo looking; ! test -e words"}
	if got, _ := l.do("branch.find_breaking", args); got["answer"] != "none" || got["onTop"] != "" {
		t.Errorf("without it: %v", got)
	}
	args["onTop"] = top
	got, message := l.do("branch.find_breaking", args)
	reason, _ := got["reason"].(string)
	if got["answer"] != "on_top" || len(got["breaking"].([]string)) != 0 || !strings.Contains(message, `fails as soon as "words" is on top`) || !strings.HasPrefix(reason, message) || !strings.Contains(reason, "looking") {
		t.Errorf("%v, %s", got, message)
	}
}
