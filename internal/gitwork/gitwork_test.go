package gitwork

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestNoExecBlocksPush(t *testing.T) {
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, remote, "init", "--bare", "-b", "main")
	runGit(t, work, "init", "-b", "main")
	runGit(t, work, "remote", "add", "origin", remote)
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", "a.txt")
	runGit(t, work, "commit", "-m", "init")
	head := runGit(t, work, "rev-parse", "HEAD")

	t.Setenv("MABUCHII_NO_EXEC", "1")
	r := In(work, "")
	_, err := r.Push(t.Context(), []string{"main"}, "", "", head)
	if err == nil || !strings.Contains(err.Error(), "NO_EXEC=1") {
		t.Fatalf("Push with MABUCHII_NO_EXEC=1 = %v, want NO_EXEC guard error", err)
	}
	if refs := runGit(t, remote, "for-each-ref", "refs/heads/main"); refs != "" {
		t.Fatalf("remote should remain untouched when NO_EXEC=1, got %q", refs)
	}
}
