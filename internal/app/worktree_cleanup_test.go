package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestForcedCleanupSaysWhatGoesAndWhereTheCopyIs(t *testing.T) {
	h := newUI(t)
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-qb", "main"}, {"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	tree := filepath.Join(t.TempDir(), "work")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "work", tree).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(tree, "idea.md"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.a.store.Create(t.Context(), "worktree", "wt-1", map[string]any{"title": "work", "path": tree, "branch": "work"}); err != nil {
		t.Fatal(err)
	}
	sp, _ := h.a.catalog.Get("worktree.cleanup")
	forced := h.a.confirmOptions(sp, map[string]any{"force": true}, "worktree", "wt-1").Body
	for _, want := range []string{"1 file not committed (+2 −0 lines)", "refs/mabuchii/kept/", "nothing is removed"} {
		if !strings.Contains(forced, want) {
			t.Errorf("the question does not say %q:\n%s", want, forced)
		}
	}
	if plain := h.a.confirmOptions(sp, nil, "worktree", "wt-1").Body; strings.Contains(plain, "copy") {
		t.Errorf("without force it talks of a copy:\n%s", plain)
	}
}
