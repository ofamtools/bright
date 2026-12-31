package pipeline

import (
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestARunSaysWhereItsWorktreeBegan(t *testing.T) {
	for name, value := range map[string]string{
		"MABUCHII_NO_EXEC": "", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@localhost", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@localhost",
	} {
		t.Setenv(name, value)
	}
	dir := t.TempDir()
	first, repo := filepath.Join(dir, "first"), filepath.Join(dir, "shop")
	gitIn(t, dir, "init", "-q", "-b", "main", first)
	gitIn(t, first, "commit", "-q", "--allow-empty", "-m", "old")
	gitIn(t, dir, "clone", "-q", first, repo)
	gitIn(t, first, "commit", "-q", "--allow-empty", "-m", "new")
	newest := gitIn(t, first, "rev-parse", "HEAD")

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(t.Context(), "pipeline", "pipe", map[string]any{
		"title": "Where", "cwd": repo, "steps": []map[string]any{{"id": "s1", "name": "Where", "kind": "shell", "command": "git rev-parse HEAD"}},
	}); err != nil {
		t.Fatal(err)
	}
	began := func() (at, says, summary, base string) {
		t.Helper()
		run, err := NewEngine(st, nil, nil).Run(t.Context(), "pipe")
		if err != nil {
			t.Fatal(err)
		}
		wt, err := st.Get(t.Context(), domain.Ref{Kind: "worktree", ID: run.StringProp("worktreeId")})
		if err != nil {
			t.Fatal(err)
		}
		log := ParseStepLogs(run)[0]
		return strings.TrimSpace(log.Output), log.AttemptLog[0], run.StringProp("summary"), wt.StringProp("baseCommit")
	}
	if at, says, summary, base := began(); at != newest || base != newest || !strings.Contains(says, "the newest origin/main") || summary != "Completed all 1 steps." {
		t.Errorf("at %s, from %s, not %s: %q, %q", at, base, newest, says, summary)
	}
	gitIn(t, repo, "remote", "set-url", "origin", filepath.Join(dir, "gone"))
	if at, says, summary, _ := began(); at != newest || !strings.Contains(says, "could not be fetched") || !strings.HasSuffix(summary, says) {
		t.Errorf("at %s, not %s: %q, %q", at, newest, says, summary)
	}
}
