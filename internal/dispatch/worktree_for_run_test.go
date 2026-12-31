package dispatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestARegisteredWorktreeIsForTheRunOnlyWhenNothingIsInItYet(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("MABUCHII_RUN_ID", "")
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "shop")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-qb", "main", repo)
	git("-C", repo, "-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-q", "--allow-empty", "-m", "first")
	d := New(st, catalog.NewDefault(), nil, nil)
	for _, run := range []string{"run-1", "run-2"} {
		if _, err := st.Create(t.Context(), "run", run, map[string]any{"title": run}); err != nil {
			t.Fatal(err)
		}
	}
	register := func(name, run, says, owner string) {
		t.Helper()
		res, err := d.Execute(t.Context(), "worktree.register", map[string]any{"path": filepath.Join(dir, name), "branch": name, "runId": run})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Message, says) {
			t.Errorf("%s for %s: %q does not say %q", name, run, res.Message, says)
		}
		wt := res.Data.(map[string]any)["worktree"].(domain.Record)
		if got := wt.StringProp("madeForRun"); got != owner {
			t.Errorf("%s is for %q, not %q", name, got, owner)
		}
	}
	git("-C", repo, "worktree", "add", "-q", "-b", "clean", filepath.Join(dir, "clean"))
	git("-C", repo, "worktree", "add", "-q", "-b", "used", filepath.Join(dir, "used"))
	if err := os.WriteFile(filepath.Join(dir, "used", "secret.env"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MABUCHII_NO_EXEC", "1")
	register("clean", "run-1", "cannot be read: MABUCHII_NO_EXEC=1 keeps Mabuchii from running git. It is shared", "")
	t.Setenv("MABUCHII_NO_EXEC", "")
	register("used", "run-1", "not committed: 1. It is shared, because of what is in it already", "")
	register("clean", "run-1", "not committed: 0. It is there for this run", "run-1")
	register("clean", "run-2", "It is shared, because the run run-1 has it", "run-1")
}
