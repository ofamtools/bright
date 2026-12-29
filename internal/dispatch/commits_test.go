package dispatch

import (
	"os/exec"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

func TestCommitRangesAndComparisons(t *testing.T) {
	d, st := newExtensionTestDispatcher(t)
	repo := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(text string) { git("commit", "-q", "--allow-empty", "-m", text) }
	git("init", "-qb", "main")
	commit("one")
	git("update-ref", "refs/remotes/origin/main", "main")
	git("switch", "-qc", "feat/x")
	commit("mine 1")
	commit("mine 2")
	git("switch", "-q", "main")
	commit("two")
	git("switch", "-q", "feat/x")
	path := gittrack.Canonical(repo)
	if _, err := st.Create(t.Context(), "repo", "repo-x", map[string]any{"title": "x", "path": path, "defaultBranch": "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(t.Context(), "worktree", "wt-x", map[string]any{"title": "x", "path": path, "repoId": "repo-x"}); err != nil {
		t.Fatal(err)
	}

	res, err := d.Execute(t.Context(), "commit.list", map[string]any{"path": repo})
	if err != nil {
		t.Fatal(err)
	}
	list := res.Data.(commitRange)
	if list.Count != 2 || list.Commits[0].Subject != "mine 2" || list.From.Subject != "one" || list.Source != "compare:"+git("rev-parse", "main~1")+".."+git("rev-parse", "HEAD") {
		t.Errorf("what the branch did: %+v", list)
	}
	res, err = d.Execute(t.Context(), "commit.list", map[string]any{"path": repo, "from": "HEAD", "to": "main", "limit": 5})
	if err != nil {
		t.Fatal(err)
	}
	if list = res.Data.(commitRange); list.Count != 1 || list.Other != 2 || !strings.Contains(list.Table(), "The other side has 2 commits") {
		t.Errorf("what main has more: %+v", list)
	}
	if _, err = d.Execute(t.Context(), "commit.list", map[string]any{"path": repo, "from": "nothing"}); err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Errorf("an unknown name gives %v", err)
	}

	counts := func() (out []string) {
		res, err := d.Execute(t.Context(), "commit.compare", map[string]any{"path": repo})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Data.(branchCompared).Rows {
			out = append(out, r.Name+" "+string(rune('0'+r.Commits)))
		}
		return out
	}
	if got := strings.Join(counts(), ", "); got != "fork point 2, main 2, main has more 1, origin/main 2, origin/main has more 0" {
		t.Errorf("the five are %s", got)
	}
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.BranchesComparisonsSetting}, "value", "main has more, remote"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(counts(), ", "); got != "main has more 1" {
		t.Errorf("the setting asks for one comparison, the answer is %s", got)
	}
}
