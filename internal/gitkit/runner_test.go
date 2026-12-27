package gitkit

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	r := NewRunner(WithEnv("GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@localhost", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@localhost", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"))
	ctx := t.Context()
	if _, err := r.Run(ctx, dir, "init", "-b", "main"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	writeTestFile(t, dir, "hello.txt", "hello\n")
	if _, err := r.Run(ctx, dir, "add", "hello.txt"); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := r.Run(ctx, dir, "commit", "-m", "initial"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	return dir
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestZeroBrightInternalImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob *.go: %v (%d)", err, len(files))
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, "bright/") {
				t.Errorf("%s imports Bright package %q; internal/gitkit must stay stdlib-only", name, p)
			}
		}
	}
}

func TestCleanEnvStripsInheritedRepoVars(t *testing.T) {
	repoA := initTestRepo(t)
	repoB := initTestRepo(t)
	writeTestFile(t, repoB, "only-in-b.txt", "b\n")

	// Poison the caller environment with repoA's GIT_DIR / GIT_WORK_TREE / GIT_INDEX_FILE / GIT_COMMON_DIR / GIT_OBJECT_DIRECTORY.
	t.Setenv("GIT_DIR", filepath.Join(repoA, ".git"))
	t.Setenv("GIT_WORK_TREE", repoA)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(repoA, ".git", "index"))
	t.Setenv("GIT_COMMON_DIR", filepath.Join(repoA, ".git"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(repoA, ".git", "objects"))
	t.Setenv("GIT_TRACE2_EVENT", "/tmp/should-be-stripped")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")

	env := CleanEnv()
	for _, banned := range []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_COMMON_DIR=", "GIT_OBJECT_DIRECTORY=", "GIT_TRACE2_EVENT="} {
		for _, kv := range env {
			if strings.HasPrefix(kv, banned) {
				t.Errorf("CleanEnv leaked %q", kv)
			}
		}
	}
	if !slices.Contains(env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("CleanEnv missing GIT_TERMINAL_PROMPT=0")
	}

	// Runner targeting repoB must inspect repoB, NOT poisoned repoA!
	r := NewRunner()
	entries, err := r.StatusZ(t.Context(), repoB, "--untracked-files=all")
	if err != nil {
		t.Fatalf("StatusZ(repoB): %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "only-in-b.txt" {
		t.Fatalf("expected only-in-b.txt from repoB, got %+v", entries)
	}
}

func TestTimeoutKillsProcessGroup(t *testing.T) {
	repo := initTestRepo(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	// Install a fake `git` earlier in PATH that spawns a grandchild sleeping 30s and records its PID.
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	r := NewRunner(WithTimeout(250*time.Millisecond), WithGrace(150*time.Millisecond))
	start := time.Now()
	_, err := r.Run(t.Context(), repo, "status")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error, got nil")
	}
	var ge *Error
	if !errors.As(err, &ge) || !ge.TimedOut {
		t.Fatalf("expected *Error with TimedOut=true, got %T %v", err, err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}

	// Verify the grandchild sleep process in the process group was killed too.
	raw, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatalf("child pid file not written: %v", rerr)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("parse child pid %q: %v", string(raw), err)
	}
	alive := true
	for range 20 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			alive = false
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if alive {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("grandchild pid %d survived process-group kill on timeout", pid)
	}
}

func TestParseZPathsWithSpacesAndSpecialChars(t *testing.T) {
	repo := initTestRepo(t)
	specials := []string{
		"dir with spaces/file name.txt",
		"quotes \"and\" 'single'.txt",
		"tab\there.txt",
	}
	for _, p := range specials {
		writeTestFile(t, repo, p, "content\n")
	}
	r := NewRunner()
	entries, err := r.StatusZ(t.Context(), repo, "--untracked-files=all")
	if err != nil {
		t.Fatalf("StatusZ: %v", err)
	}
	var got []string
	for _, e := range entries {
		if !e.Untracked {
			t.Errorf("expected untracked entry for %q, got %+v", e.Path, e)
		}
		got = append(got, e.Path)
	}
	slices.Sort(got)
	want := slices.Clone(specials)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("StatusZ paths mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	// Also verify rename handling in ParseStatusZ and ParseDiffNamesZ.
	rawRename := []byte("R  new name with space.txt\x00old name with space.txt\x00 M dirty file.txt\x00")
	parsed, err := ParseStatusZ(rawRename)
	if err != nil {
		t.Fatalf("ParseStatusZ: %v", err)
	}
	if len(parsed) != 2 || parsed[0].Path != "new name with space.txt" || parsed[0].OrigPath != "old name with space.txt" || parsed[1].Path != "dirty file.txt" {
		t.Fatalf("unexpected ParseStatusZ result: %+v", parsed)
	}
	diffNames := ParseDiffNamesZ([]byte("a b.txt\x00c\td.txt\x00"))
	if !slices.Equal(diffNames, []string{"a b.txt", "c\td.txt"}) {
		t.Fatalf("unexpected ParseDiffNamesZ: %q", diffNames)
	}
}

func TestKitFacadeEndToEnd(t *testing.T) {
	repo := initTestRepo(t)
	r := NewRunner(WithEnv("GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@localhost", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@localhost", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"))
	kit := NewKit(repo, r)
	ctx := t.Context()

	st, err := kit.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Branch != "main" || st.Dirty() {
		t.Fatalf("expected clean main, got %+v", st)
	}

	writeTestFile(t, repo, "hello.txt", "hello world\n")
	files, err := kit.Files(ctx)
	if err != nil || len(files) != 1 || files[0].Path != "hello.txt" {
		t.Fatalf("Files: %+v, err=%v", files, err)
	}
	diff, err := kit.Diff(ctx)
	if err != nil || !strings.Contains(diff, "+hello world") {
		t.Fatalf("Diff: %q, err=%v", diff, err)
	}
	if _, err := r.Run(ctx, repo, "add", "hello.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := kit.Commit(ctx, "second commit"); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	commits, err := kit.Log(ctx, 5, "")
	if err != nil || len(commits) != 2 || commits[0].Subject != "second commit" {
		t.Fatalf("Log: %+v, err=%v", commits, err)
	}

	// AddWorktree + PreviewMerge + Merge + RemoveWorktree (backup ref preserved!)
	wt := filepath.Join(t.TempDir(), "wt-feat")
	created, err := kit.AddWorktree(ctx, wt, "feat", "main")
	if err != nil || !created {
		t.Fatalf("AddWorktree: created=%v err=%v", created, err)
	}
	writeTestFile(t, wt, "feat.txt", "feature\n")
	if _, err := r.Run(ctx, wt, "add", "feat.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewKit(wt, r).Commit(ctx, "feat commit"); err != nil {
		t.Fatal(err)
	}
	prev, err := kit.PreviewMerge(ctx, "main", "feat")
	if err != nil || !prev.Clean || prev.Tree == "" {
		t.Fatalf("PreviewMerge: %+v err=%v", prev, err)
	}
	if _, err := kit.Merge(ctx, "feat"); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	backupRef, err := kit.RemoveWorktree(ctx, wt, false)
	if err != nil || !strings.HasPrefix(backupRef, BackupRefPrefix) {
		t.Fatalf("RemoveWorktree: backupRef=%q err=%v", backupRef, err)
	}
	if _, err := r.Run(ctx, repo, "rev-parse", "--verify", "--quiet", backupRef+"^{commit}"); err != nil {
		t.Fatalf("backup ref %q missing after RemoveWorktree: %v", backupRef, err)
	}
}

func TestPreviewMergeNamesOnlyTheFilesThatClash(t *testing.T) {
	repo := initTestRepo(t)
	r := NewRunner(WithEnv("GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@localhost", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@localhost", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"))
	git := func(args ...string) {
		t.Helper()
		if _, err := r.Run(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("branch", "feat")
	for _, branch := range []string{"main", "feat"} {
		git("checkout", "-q", branch)
		writeTestFile(t, repo, "hello.txt", branch+"\n")
		writeTestFile(t, repo, "with space.txt", branch+"\n")
		git("add", ".")
		git("commit", "-m", branch)
	}
	prev, err := NewKit(repo, r).PreviewMerge(t.Context(), "main", "feat")
	if err != nil || prev.Clean || prev.Tree == "" {
		t.Fatalf("PreviewMerge: %+v err=%v", prev, err)
	}
	if want := []string{"hello.txt", "with space.txt"}; !slices.Equal(prev.Conflicts, want) {
		t.Fatalf("Conflicts = %q, want %q", prev.Conflicts, want)
	}
}

func TestExecThatCannotStartHasNoExitCodeZero(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	res, err := NewRunner().Run(t.Context(), "", "status")
	var ge *Error
	if !errors.As(err, &ge) || ge.ExitCode != -1 || res.ExitCode != -1 {
		t.Fatalf("result code %d, err %#v; want -1 in both", res.ExitCode, err)
	}
}
