package dispatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// Right before a worktree goes, git says what is checked out there. The record can be old.
func TestAWorktreeWithNewWorkStays(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "0")
	repo, tree := filepath.Join(t.TempDir(), "repo"), filepath.Join(t.TempDir(), "tree")
	git := func(dir string, args ...string) {
		t.Helper()
		args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(".", "init", "-qb", "main", repo)
	git(repo, "commit", "-q", "--allow-empty", "-m", "one")
	git(repo, "worktree", "add", "-qb", "work", tree)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec, err := st.Create(t.Context(), "worktree", "wt", map[string]any{"path": tree, "branch": "work", "baseBranch": "main"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		err := headLanded(t.Context(), st, rec.ID, repo, domain.WorkTree{Path: tree, Branch: "work"})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	check("")
	// The owner's git may leave new files out. They still keep the worktree.
	git(repo, "config", "status.showUntrackedFiles", "no")
	note := filepath.Join(tree, "note.txt")
	if err := os.WriteFile(note, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.CleanupWorktreeNow(t.Context(), st, rec.ID, false); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Errorf("a worktree with a new file was not refused: %v", err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatal(err)
	}
	git(tree, "commit", "-q", "--allow-empty", "-m", "two")
	check("not in main")
	git(tree, "checkout", "-q", "--detach", "main")
	check("no branch")
}
