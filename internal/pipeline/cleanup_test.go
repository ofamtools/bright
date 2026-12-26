package pipeline

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// newRepo is a made-up repo with one commit, away from the settings of the user.
func newRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("BRIGHT_NO_EXEC", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	repo := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-qb", "main")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@localhost")
	for _, name := range []string{"mine", "theirs", "both", "old"} {
		write(t, repo, name, "one\n")
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "first")
	return repo
}

// trackedTree adds a worktree on the branch "work" with one commit that is not merged, and its records.
func trackedTree(t *testing.T) (st *store.Store, repo, wt string) {
	t.Helper()
	repo = newRepo(t)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	wt = repo + "-work"
	gitIn(t, repo, "worktree", "add", "-q", "-b", "work", wt)
	write(t, wt, "a", "1\n")
	gitIn(t, wt, "add", "a")
	gitIn(t, wt, "commit", "-qm", "not merged")
	if _, err := st.Create(t.Context(), "repo", "repo-1", map[string]any{"path": repo}); err != nil {
		t.Fatal(err)
	}
	props := map[string]any{"title": "work", "path": wt, "branch": "work", "baseBranch": "main", "repoId": "repo-1", "status": "active"}
	if _, err := st.Create(t.Context(), "worktree", "wt-1", props); err != nil {
		t.Fatal(err)
	}
	return st, repo, wt
}

func TestCleanupOfAFolderThatIsGoneNamesTheBranch(t *testing.T) {
	st, repo, wt := trackedTree(t)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", false)
	if err != nil || !strings.Contains(msg, "The branch work is still there, with 1 commit not merged") {
		t.Errorf("%q, %v", msg, err)
	}
	gitIn(t, repo, "rev-parse", "--verify", "work")
}

func TestCleanupThatStopsHalfWaySaysHowToGetItBack(t *testing.T) {
	st, repo, wt := trackedTree(t)
	write(t, wt, "idea.md", "one\n")
	// Git cannot delete what it knows of the worktree.
	logs := filepath.Join(repo, ".git", "worktrees", filepath.Base(wt), "logs")
	if err := os.Chmod(logs, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(logs, 0o700) })
	_, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
	if err == nil || !strings.Contains(err.Error(), "half way") || !strings.Contains(err.Error(), "worktree add --detach") {
		t.Errorf("got %v", err)
	}
	rec, err := st.Get(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"})
	if err != nil || rec.StringProp("status") == "removed" || !strings.Contains(rec.StringProp("keptCopy"), "worktree add --detach") {
		t.Errorf("the record says %v, %v", rec.Props, err)
	}
}

func TestForcedCleanupKeepsACopyOrRemovesNothing(t *testing.T) {
	st, repo, wt := trackedTree(t)
	write(t, wt, "idea.md", "one\ntwo\n")

	// The place for the copy is taken by a file, so git cannot make it.
	blocked := filepath.Join(repo, ".git", "refs", "bright")
	write(t, filepath.Dir(blocked), "bright", "x")
	_, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
	if err == nil || !strings.Contains(err.Error(), "nothing is removed") {
		t.Errorf("without a copy: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(wt, "idea.md")); serr != nil {
		t.Fatalf("the file is gone without a copy: %v", serr)
	}
	gitIn(t, repo, "rev-parse", "--verify", "work")
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}

	msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(wt); serr == nil {
		t.Error("the worktree is still there")
	}
	for _, want := range []string{"1 file not committed (+2 −0 lines) and 1 commit not merged", "worktree add --detach", " branch work refs/bright/kept/wt-1-"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message does not say %q:\n%s", want, msg)
		}
	}
	rec, err := st.Get(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"})
	if err != nil || rec.StringProp("status") != "removed" || !strings.Contains(rec.StringProp("keptCopy"), "refs/bright/kept/") {
		t.Errorf("the record says %v, %v", rec.Props, err)
	}
	ref := strings.Fields(gitIn(t, repo, "for-each-ref", "--format=%(refname)", "refs/bright/kept/*/files"))
	if len(ref) != 1 || gitIn(t, repo, "show", ref[0]+":idea.md") != "one\ntwo" {
		t.Errorf("the copy is %v", ref)
	}
}
