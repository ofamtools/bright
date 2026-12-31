package coordination

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

func TestDirtySaysWhatIsOnlyHereAndNeverMoreThanItKnowsAboutWho(t *testing.T) {
	ownGit(t)
	dir := gittrack.Canonical(t.TempDir())
	repo, other := filepath.Join(dir, "shop"), filepath.Join(dir, "a")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-qb", "main")
	for _, f := range []string{"cart.go", "pay.go", "menu.go", "old.go"} {
		write(t, filepath.Join(repo, f), "one\ntwo\n")
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "start")
	git(t, dir, "clone", "-q", "--bare", repo, "far")
	git(t, repo, "remote", "add", "origin", filepath.Join(dir, "far"))
	git(t, repo, "fetch", "-q")
	git(t, repo, "worktree", "add", "-qb", "a", other)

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
	add("repo", "r", map[string]any{"title": "shop", "path": repo, "defaultBranch": "main"})
	add("worktree", "w-main", map[string]any{"path": repo, "branch": "main", "repoId": "r", "status": "active", "mainCheckout": true})
	add("worktree", "w-a", map[string]any{"path": other, "branch": "a", "repoId": "r", "status": "active"})
	add("worktree", "w-gone", map[string]any{"path": filepath.Join(dir, "gone"), "branch": "gone", "repoId": "r", "status": "active"})
	add("pane", "p-1", map[string]any{"title": "claude", "runStatus": "running", "worktreeId": "w-a"})
	add("pane", "p-2", map[string]any{"title": "codex", "runStatus": "idle", "worktreeId": "w-a"})
	add("lane", "l-a", map[string]any{"title": "cart", "laneStatus": "running", "paneId": "p-1", "worktreeId": "w-a"})
	// claude works from now on; codex had a turn that ended a moment later.
	add("turn", "t-1", map[string]any{"paneId": "p-1", "status": "working", "prompt": "go"})
	add("turn", "t-2", map[string]any{"paneId": "p-2", "status": "answered", "prompt": "go", "replyAt": []string{time.Now().Add(time.Minute).UTC().Format(time.RFC3339)}})

	touch := func(name string, after time.Duration) {
		t.Helper()
		at := time.Now().Add(after)
		if err := os.Chtimes(filepath.Join(other, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(other, "cart.go"), "one\nthree\nfour\n")
	touch("cart.go", time.Hour) // only claude was still at work
	write(t, filepath.Join(other, "new one.go"), "a\nb\nc\n")
	touch("new one.go", 30*time.Second) // both were
	write(t, filepath.Join(other, "pay.go"), "one\n")
	git(t, other, "add", "pay.go")
	touch("pay.go", -time.Hour) // nobody was
	if err := os.Remove(filepath.Join(other, "old.go")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "cart.go"), "one\n")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(repo, "cart.go"), old, old); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "menu.go"), "committed\n")
	git(t, repo, "commit", "-qm", "menu", "menu.go")
	index, err := os.ReadFile(filepath.Join(repo, ".git", "worktrees", "a", "index"))
	if err != nil {
		t.Fatal(err)
	}

	recs, err := Load(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := recs.Dirty(t.Context(), NewWhereabouts())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, tree := range b.Trees {
		order = append(order, tree.WorktreeID)
	}
	if want := []string{"w-main", "w-gone", "w-a"}; !slices.Equal(order, want) {
		t.Fatalf("the worktrees are %v, want %v", order, want)
	}
	if n := b.Counts(); n != (domain.DirtyCounts{Nobody: 1, Worked: 4, Commits: 1, Unread: 1}) {
		t.Errorf("counts = %+v", n)
	}
	a, _ := b.Tree("w-a")
	got := map[string]string{}
	for _, f := range a.List.Files {
		got[f.Path] = strings.Join([]string{f.Letter, f.Staged, domain.LinesText(f.Added, f.Removed), f.OnlyHere(), f.By.Text()}, "|")
	}
	for path, want := range map[string]string{
		"cart.go":    "M||+2 −1|3 lines|likely claude",
		"new one.go": "??||+3|whole file|claude or codex",
		"pay.go":     "M|staged|−1|1 line|not known",
		"old.go":     "D||−2|nothing|not known",
	} {
		if got[path] != want {
			t.Errorf("%s = %q, want %q", path, got[path], want)
		}
	}
	if f := a.List.Files; f[0].Path != "pay.go" || len(f[2].Also) != 1 || f[2].Also[0].Branch != "main" {
		t.Errorf("the oldest first, and cart.go also in main: %+v", f)
	}
	for ref, files := range map[domain.Ref]int{{Kind: "lane", ID: "l-a"}: 4, {Kind: "pane", ID: "p-1"}: 4, {Kind: "worktree", ID: "w-main"}: 1, {Kind: "lane", ID: "none"}: 0} {
		trees, ok := b.Of(ref)
		n := 0
		for _, tree := range trees {
			n += tree.List.Count
		}
		if !ok || n != files {
			t.Errorf("%s has %d files, want %d", ref, n, files)
		}
	}

	d, err := gittrack.DiffFile(t.Context(), a.List.Source, "cart.go")
	if err != nil || d.Added != 2 || d.Removed != 1 || len(d.Parts) != 1 || d.Parts[0].Lines[1] != (domain.DiffLine{Old: 2, Kind: "-", Text: "two"}) {
		t.Errorf("diff = %+v, %v", d, err)
	}
	for _, path := range []string{"../shop/cart.go", "menu.go"} {
		if d, err := gittrack.DiffFile(t.Context(), a.List.Source, path); err == nil {
			t.Errorf("%s has a diff: %+v", path, d)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(repo, ".git", "worktrees", "a", "index")); string(after) != string(index) {
		t.Error("reading wrote the index of the worktree")
	}
}

// ownGit keeps the settings of whoever runs the tests out of git.
func ownGit(t *testing.T) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
}

func TestDirtyFindsSubagentsByTheirCallsAndNeverCallsAFreshWorktreeLeft(t *testing.T) {
	ownGit(t)
	dir := gittrack.Canonical(t.TempDir())
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now()
	stamp := func(before time.Duration) string { return now.Add(-before).UTC().Format(time.RFC3339Nano) }
	// shop-a begins with the path of shop; both are worktrees.
	for name, age := range map[string]time.Duration{"shop": time.Hour, "shop-a": 3 * time.Minute, "fresh": time.Minute, "left": time.Hour} {
		tree := filepath.Join(dir, name)
		if err := os.Mkdir(tree, 0o755); err != nil {
			t.Fatal(err)
		}
		git(t, tree, "init", "-qb", "main")
		write(t, filepath.Join(tree, "cart.go"), "one\n")
		if err := os.Chtimes(filepath.Join(tree, "cart.go"), now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Upsert(t.Context(), "worktree", name, map[string]any{"path": tree, "branch": "main", "status": "active"}); err != nil {
			t.Fatal(err)
		}
	}
	talk := filepath.Join(dir, "talk.jsonl")
	helper := filepath.Join(dir, "talk", "subagents", "agent-1")
	if err := os.MkdirAll(filepath.Dir(helper), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, talk, "")
	write(t, helper+".meta.json", `{"description":"Build the cart"}`)
	write(t, helper+".jsonl", `{"type":"assistant","timestamp":"`+stamp(4*time.Minute)+`","cwd":"`+filepath.Join(dir, "left")+`","message":{"content":[{"type":"tool_use","id":"1","name":"Bash","input":{"command":"cd `+filepath.Join(dir, "shop-a")+` && make"}}]}}
{"type":"user","timestamp":"`+stamp(2*time.Minute)+`","message":{"content":[{"type":"tool_result","tool_use_id":"1"}]}}
`)
	for kind, props := range map[string]map[string]any{
		"pane": {"title": "claude", "runStatus": "running", "worktreeId": "shop"},
		"turn": {"paneId": "pane", "status": "working", "harness": "claude", "transcriptPath": talk, "prompt": "go"},
	} {
		if _, err := st.Upsert(t.Context(), kind, kind, props); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := Load(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := recs.Dirty(t.Context(), NewWhereabouts())
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"shop":   "true|claude, not at work now|not known",
		"shop-a": "true|claude › Build the cart, at work for 4m|likely claude › Build the cart",
		"fresh":  "true|somebody, not known who, 1m ago|not known",
		"left":   "false|no agent that Mabuchii knows of|not known",
	} {
		tree, _ := b.Tree(id)
		got := fmt.Sprintf("%v|%s|", tree.WorkedOn(), tree.AgentText(now))
		for _, f := range tree.List.Files {
			got += f.By.Text()
		}
		if got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
}
