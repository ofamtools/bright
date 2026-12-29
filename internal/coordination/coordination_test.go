package coordination

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBoardReadsOverlapsFromRealWorktrees(t *testing.T) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	dir := gittrack.Canonical(t.TempDir())
	repo := filepath.Join(dir, "shop")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-qb", "main")
	for _, f := range []string{"cart.go", "pay.go", "menu.go"} {
		write(t, filepath.Join(repo, f), "one\n")
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "start")

	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Upsert(t.Context(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("repo", "r", map[string]any{"title": "shop", "path": repo, "defaultBranch": "main", "releasePaneId": "p-gone"})
	add("pane", "p-gone", map[string]any{"title": "gone", "runStatus": "exited"})
	for _, n := range []string{"a", "b", "c", "d"} {
		path := filepath.Join(dir, n)
		git(t, repo, "worktree", "add", "-qb", n, path)
		add("worktree", "w-"+n, map[string]any{"path": path, "branch": n, "repoId": "r", "status": "active", "dirty": true})
		add("pane", "p-"+n, map[string]any{"title": "agent " + n, "runStatus": "idle", "worktreeId": "w-" + n})
	}
	// a commits cart.go; b changes it without a commit; c has only a new file and no lane;
	// d changed nothing yet, but says it will change everything in "docs" and cart.go.
	write(t, filepath.Join(dir, "a", "cart.go"), "two\n")
	git(t, filepath.Join(dir, "a"), "commit", "-qam", "cart")
	write(t, filepath.Join(dir, "a", "menu.go"), "two\n")
	write(t, filepath.Join(dir, "b", "cart.go"), "three\n")
	if err := os.Mkdir(filepath.Join(dir, "c", "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "c", "docs", "new.md"), "x\n")
	// Newer work on main is not a change of a.
	write(t, filepath.Join(repo, "pay.go"), "two\n")
	git(t, repo, "commit", "-qam", "pay")
	for _, n := range []string{"a", "b"} {
		add("lane", "l-"+n, map[string]any{"title": "work " + n, "laneStatus": "running", "paneId": "p-" + n, "worktreeId": "w-" + n})
	}
	add("lane", "l-d", map[string]any{"title": "work d", "laneStatus": "running", "paneId": "p-d", "worktreeId": "w-d", "files": "docs/*, " + filepath.Join(dir, "d", "cart.go")})
	add("lane", "l-old", map[string]any{"title": "left open", "laneStatus": "running", "paneId": "p-gone", "worktreeId": "w-a"})
	add("lane", "l-done", map[string]any{"title": "finished", "laneStatus": "merged", "paneId": "p-gone", "worktreeId": "w-a"})

	recs, err := Load(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec, wt, ok := recs.Find(filepath.Join(dir, "c", "docs"))
	if !ok || wt.ID != "w-c" {
		t.Fatalf("a folder in a worktree is worktree %q of %q", wt.ID, rec.ID)
	}
	b := recs.Board(t.Context(), rec)
	got := map[string]string{}
	for _, it := range b.Items {
		line := string(it.Group) + " " + strings.Join(it.Changed, ",")
		var with []string
		for _, o := range it.Overlaps {
			with = append(with, o.With.ID+":"+strings.Join(o.Files, "+"))
		}
		slices.Sort(with)
		got[it.Ref().ID] = line + " | " + strings.Join(with, " ")
	}
	want := map[string]string{
		"l-a":    "now cart.go,menu.go | l-b:cart.go l-d:cart.go",
		"l-b":    "now cart.go | l-a:cart.go l-d:cart.go",
		"w-c":    "now docs/new.md | l-d:docs/new.md",
		"l-d":    "now  | l-a:cart.go l-b:cart.go w-c:docs/new.md",
		"l-old":  "nobody cart.go,menu.go | ",
		"l-done": "done  | ",
	}
	for id, line := range want {
		if got[id] != line {
			t.Errorf("%s = %q, want %q", id, got[id], line)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the board has %d lines, want %d: %v", len(got), len(want), got)
	}
	if !b.Release.Held() || b.Release.PaneOpen {
		t.Errorf("the turn of a closed pane: %+v", b.Release)
	}
	// The Worktrees and Repos tabs: the same worktrees, with their files counted by git.
	repos := recs.Checkouts(t.Context())
	if len(repos) != 1 || len(repos[0].Lanes) != 4 || len(repos[0].Panes()) != 4 || !repos[0].Release.Held() {
		t.Fatalf("repos = %+v", repos)
	}
	trees := map[string]string{}
	for _, wt := range repos[0].Trees {
		trees[wt.ID] = fmt.Sprintf("%d edits, %d lanes, %d panes", wt.Edits, len(wt.Lanes), len(wt.Panes))
	}
	for id, line := range map[string]string{
		"w-a": "1 edits, 3 lanes, 1 panes", "w-b": "1 edits, 1 lanes, 1 panes",
		"w-c": "1 edits, 0 lanes, 1 panes", "w-d": "0 edits, 1 lanes, 1 panes",
	} {
		if trees[id] != line {
			t.Errorf("worktree %s has %s, want %s", id, trees[id], line)
		}
	}
	if got := domain.SharedPaths([]string{"internal"}, nil, []string{"internal/app"}, nil); !slices.Equal(got, []string{"internal/app"}) {
		t.Errorf("a folder inside a declared folder: %v", got)
	}
}
