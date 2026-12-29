package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/page/filelist"
)

// newDirty is a repo with three dirty files, and nobody at work.
func newDirty(t *testing.T) (u *hubUI, repo string) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	repo = gittrack.Canonical(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-qb", "main")
	write("cart.go", "one\ntwo\n")
	write("menu.go", "one\n")
	git("add", ".")
	git("commit", "-qm", "start")
	write("cart.go", "one\nthe new line\n")
	write("menu.go", "one\nmore\n")
	write("pay.go", "pay\n")
	old := time.Now().Add(-time.Hour) // a fresh change means that somebody is there
	for _, name := range []string{"cart.go", "menu.go", "pay.go"} {
		if err := os.Chtimes(filepath.Join(repo, name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	u = newHub(t, 132, 40)
	u.add("repo", "r", map[string]any{"title": "shop", "path": repo, "defaultBranch": "main"})
	u.add("worktree", "w", map[string]any{"title": "shop (main)", "path": repo, "branch": "main", "repoId": "r", "status": "active", "mainCheckout": true})
	return u, repo
}

func TestDirtyPageKeepsTheFileAndIsOptional(t *testing.T) {
	u, repo := newDirty(t)
	u.press("g", "~")
	u.waitFor("3 dirty files that nobody is working on")
	if n := u.a.dirtyCount(); n != 3 {
		t.Errorf("the number beside Work is %d, want 3", n)
	}
	file := func(want string) {
		t.Helper()
		u.screen()
		if f, _ := u.a.hostedFacts(); f.Extra["file"] != want {
			t.Errorf("the cursor is on %q, want %q\n%s", f.Extra["file"], want, u.screen())
		}
	}
	u.press("/")
	u.typed("menu")
	u.press("enter", "j", "enter")
	file("menu.go")
	u.waitFor("since the last commit")
	u.press("esc") // the search
	file("menu.go")
	u.press("esc") // the worktree
	u.waitFor("NOBODY IS WORKING ON IT")
	file("menu.go")
	u.press("x")
	u.waitFor("This page only reads")
	u.press("k", "k", "g", "F") // the line of the worktree
	if got := u.choices(); len(got) != 4 || got[0].ID != repo {
		t.Errorf("g F on a worktree offers %v", got)
	}
	u.press("esc", "esc")

	u.set("setting", domain.DirtyPageSetting, "value", false)
	u.press("g", "u")
	if strings.Contains(u.screen(), "Dirty") || u.a.dirtyCount() != 0 {
		t.Errorf("the tab or its number is there with the setting off:\n%s", u.screen())
	}
}

func TestRecordPageListsDirtyFiles(t *testing.T) {
	u, repo := newDirty(t)
	show := func() { u.press("g", "~"); u.waitFor("NOBODY"); u.press("g", "o") }
	show()
	u.waitFor("DIRTY (3)")
	for range 40 {
		if f, _ := u.a.hostedFacts(); f.Extra["file"] == "cart.go" {
			break
		}
		u.press("j")
		u.screen()
	}
	u.press("g", "F")
	if want := shownFile(filepath.Join(repo, "cart.go")); u.a.ui.statusMsg != want {
		t.Errorf("g F says %q", u.a.ui.statusMsg)
	}
	u.press("enter")
	u.waitFor("the new line")
	u.press("esc")
	u.waitFor("DIRTY (3)")

	u.set("setting", domain.DirtyOnRecordsSetting, "value", false)
	show()
	u.wantNoText("the page", u.screen(), "DIRTY")

	// The same facts for agents, as values and as text.
	res, err := u.a.dispatcher.Execute(t.Context(), "changed_file.list", map[string]any{"path": repo})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Data.(interface{ Table() string }).Table(); !strings.Contains(text, "pay.go") || !strings.Contains(text, "whole file") {
		t.Errorf("list = %s", text)
	}
	res, err = u.a.dispatcher.Execute(t.Context(), "changed_file.diff", map[string]any{"source": "dirty:w", "file": "cart.go"})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Data.(domain.FileDiff).Table(); !strings.Contains(text, "-two\n+the new line\n") {
		t.Errorf("diff = %s", text)
	}
	if err := u.a.runAction(filelist.OpenDiff, map[string]any{"source": "commit:abc", "file": "cart.go"}); err == nil {
		t.Error("a source that cannot be read yet says nothing")
	}
}
