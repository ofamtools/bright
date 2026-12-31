package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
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

// writeEarlier writes a file as if an hour ago: a fresh one means that somebody is at work there.
func writeEarlier(t *testing.T, dir, name, text string) {
	t.Helper()
	path, old := filepath.Join(dir, name), time.Now().Add(-time.Hour)
	if err := errors.Join(os.WriteFile(path, []byte(text), 0o755), os.Chtimes(path, old, old)); err != nil {
		t.Fatal(err)
	}
}

// newRepo is a made-up repo with one commit, away from the settings of the user.
func newRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "")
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
		writeEarlier(t, repo, name, "one\n")
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "first")
	return repo
}

// trackedTree adds a worktree on the branch "work" with one commit that is not merged, and its records.
func trackedTree(t *testing.T) (st *store.Store, repo, wt string) {
	t.Helper()
	repo = newRepo(t)
	st, err := store.Open(filepath.Join(filepath.Dir(repo), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	wt = repo + "-work"
	gitIn(t, repo, "worktree", "add", "-q", "-b", "work", wt)
	writeEarlier(t, wt, "a", "1\n")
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
	writeEarlier(t, wt, "idea.md", "one\n")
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
	writeEarlier(t, wt, "idea.md", "one\ntwo\n")

	// The place for the copy is taken by a file, so git cannot make it.
	blocked := filepath.Join(repo, ".git", "refs", "mabuchii")
	writeEarlier(t, filepath.Dir(blocked), "mabuchii", "x")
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
	for _, want := range []string{"1 file not committed (+2 −0 lines) and 1 commit not merged", "worktree add --detach", " branch work refs/mabuchii/kept/wt-1-"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message does not say %q:\n%s", want, msg)
		}
	}
	rec, err := st.Get(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"})
	if err != nil || rec.StringProp("status") != "removed" || !strings.Contains(rec.StringProp("keptCopy"), "refs/mabuchii/kept/") {
		t.Errorf("the record says %v, %v", rec.Props, err)
	}
	ref := strings.Fields(gitIn(t, repo, "for-each-ref", "--format=%(refname)", "refs/mabuchii/kept/*/files"))
	if len(ref) != 1 || gitIn(t, repo, "show", ref[0]+":idea.md") != "one\ntwo" {
		t.Errorf("the copy is %v", ref)
	}
}

func record(t *testing.T, st *store.Store) domain.Record {
	t.Helper()
	rec, err := st.Get(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// comesBack follows the commands on the record.
func comesBack(t *testing.T, st *store.Store, wt string) {
	t.Helper()
	rec := record(t, st)
	if rec.StringProp("status") != "removed" || rec.Props[removingProp] != nil {
		t.Errorf("the record says %v", rec.Props)
	}
	if out, err := exec.Command("sh", "-ec", rec.StringProp("keptCopy")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, out, rec.StringProp("keptCopy"))
	}
	for name, want := range map[string]string{"idea.md": "one\ntwo\n", "mine": "changed\n", "a": "1\n", "old": "one\n", "new 150": "x\n"} {
		if got, err := os.ReadFile(filepath.Join(wt+"-kept", name)); err != nil || string(got) != want {
			t.Errorf("%s came back as %q, %v", name, got, err)
		}
	}
	for _, gone := range []string{wt, wt + ".mabuchii-removing", wt + ".written-1"} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s is still there", gone)
		}
	}
	if branch, n := gitIn(t, wt+"-kept", "log", "-1", "--format=%s", "work"), gitIn(t, wt+"-kept", "worktree", "list"); branch != "not merged" || strings.Contains(n, wt+" ") {
		t.Errorf("the branch is at %q, and git has\n%s", branch, n)
	}
}

func fullTree(t *testing.T) (st *store.Store, repo, wt string) {
	st, repo, wt = trackedTree(t)
	writeEarlier(t, wt, "idea.md", "one\ntwo\n")
	writeEarlier(t, wt, "mine", "changed\n")
	for i := range 200 {
		writeEarlier(t, wt, fmt.Sprintf("new %d", i), "x\n")
	}
	return st, repo, wt
}

// TestCleanupChild is a program of its own, for the test that kills it.
func TestCleanupChild(t *testing.T) {
	db := os.Getenv("CLEANUP_CHILD")
	if db == "" {
		t.Skip("only for TestCleanupThatIsKilled")
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true); err != nil {
		t.Fatal(err)
	}
}

// killer is a git that kills the program that calls it, at the call with this number: before the
// call, right after it, or a moment after it. With no number it notes for each call what is on the disk by then.
const killer = `#!/bin/sh
n=$(($(cat "$KILL_DIR/count") + 1))
echo $n > "$KILL_DIR/count"
[ "$KILL_AT" = 0 ] && echo "$(ls -lnAR "$KILL_TREE" | cksum | tr ' ' -) $*" >> "$KILL_DIR/calls"
[ $n = "$KILL_AT" ] && [ "$KILL_HOW" = before ] && { kill -9 $PPID; exit 1; }
"$KILL_GIT" "$@"
code=$?
if [ $n = "$KILL_AT" ]; then
	case "$KILL_HOW" in
	after) kill -9 $PPID ;;
	*) (sleep "$KILL_HOW"; kill -9 $PPID) >/dev/null 2>&1 </dev/null & ;;
	esac
fi
exit $code
`

func TestCleanupThatIsKilled(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	try := func(t *testing.T, at int, how string) (calls []string, killed bool) {
		st, _, wt := fullTree(t)
		dir := t.TempDir()
		writeEarlier(t, dir, "git", killer)
		writeEarlier(t, dir, "count", "0")
		child := exec.Command(os.Args[0], "-test.run=^TestCleanupChild$")
		child.Env = append(os.Environ(), "CLEANUP_CHILD="+st.Path(), "PATH="+dir+":"+os.Getenv("PATH"), "KILL_DIR="+dir, "KILL_TREE="+filepath.Dir(wt), "KILL_GIT="+git, fmt.Sprint("KILL_AT=", at), "KILL_HOW="+how)
		out, err := child.CombinedOutput()
		if killed = err != nil; killed && !strings.Contains(err.Error(), "killed") {
			t.Fatalf("%v: %s", err, out)
		}
		text, _ := os.ReadFile(filepath.Join(dir, "calls"))
		calls = strings.Split(strings.TrimSpace(string(text)), "\n")
		cut := record(t, st).Props[removingProp] != nil
		msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
		if err != nil {
			t.Fatalf("the next cleanup: %v", err)
		}
		if killed && !strings.Contains(msg, "worktree add --detach") {
			t.Errorf("the message does not say how to get it back: %s", msg)
		}
		if cut != strings.Contains(msg, "was cut off") {
			t.Errorf("cut off is %v, and the message says: %s", cut, msg)
		}
		comesBack(t, st, wt)
		return calls, killed
	}
	calls, _ := try(t, 0, "before")
	lock := slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, "worktree lock") }) + 1
	forget := slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, "worktree remove") }) + 1
	if lock == 0 || forget == 0 {
		t.Fatalf("the calls are %q", calls)
	}
	disk := func(at int) string { state, _, _ := strings.Cut(calls[at-1], " "); return state }
	var all sync.WaitGroup
	free := make(chan struct{}, 4) // so many at once
	kill := func(name string, at int, how string) {
		all.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			t.Run(name, func(t *testing.T) { try(t, at, how) })
		})
	}
	for at := lock; at <= len(calls); at++ {
		if at == lock || disk(at) != disk(at-1) { // else it is the same moment as the call before
			kill(fmt.Sprintf("before call %d", at), at, "before")
		}
	}
	kill("before the rename", lock, "after")
	for _, how := range []string{"0.002", "0.005", "0.01", "0.02"} { // while files are deleted
		kill("deleting for "+how, forget-1, how)
	}
	all.Wait()
}

func TestTwoCleanupsAtOnce(t *testing.T) {
	for range 4 {
		st, _, wt := fullTree(t)
		var all sync.WaitGroup
		for i := range 3 {
			all.Go(func() {
				time.Sleep(time.Duration(i) * 200 * time.Millisecond)
				if msg, err := CleanupWorktreeNow(context.Background(), st, "wt-1", true); err != nil || !strings.Contains(msg, "worktree add --detach") {
					t.Errorf("%q, %v", msg, err)
				}
			})
		}
		all.Wait()
		comesBack(t, st, wt)
	}
}

func TestCleanupThroughALinkFindsItsFolderAgain(t *testing.T) {
	st, _, wt := fullTree(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"}, map[string]any{"path": link}); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop here")
	var u gittrack.Unfinished
	if _, err := gittrack.Remove(t.Context(), gittrack.Removal{Worktree: link, Branch: "work", Base: "main", Name: "wt-1", Force: true, Save: func(saved gittrack.Unfinished) error {
		u = saved
		return stop
	}}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if err := os.Rename(u.Home, u.Aside); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"}, map[string]any{removingProp: u}); err != nil {
		t.Fatal(err)
	}
	if msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true); err != nil || !strings.Contains(msg, "is in its place") {
		t.Fatalf("%q, %v", msg, err)
	}
	comesBack(t, st, wt)
}

func TestCleanupWithoutAFolderOnTheRecord(t *testing.T) {
	st, _, _ := trackedTree(t)
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"}, map[string]any{"path": ""}); err != nil {
		t.Fatal(err)
	}
	if msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true); err == nil {
		t.Errorf("it says %q", msg)
	}
}

func TestNoTimedCleanupBeginsAfterTheStop(t *testing.T) {
	st, repo, wt := trackedTree(t)
	gitIn(t, repo, "merge", "-q", "work")
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"}, map[string]any{"autoDelete": true}); err != nil {
		t.Fatal(err)
	}
	for _, stopped := range []bool{true, false} {
		e := NewEngine(st, nil, nil)
		if stopped {
			e.StopCleanups(time.Second)
		}
		e.cleanups.schedule(st, "wt-1", time.Millisecond)
		time.Sleep(50 * time.Millisecond)
		if !e.StopCleanups(30 * time.Second) {
			t.Fatal("it did not wait")
		}
		if _, err := os.Lstat(wt); (err == nil) != stopped {
			t.Errorf("stopped %v, and the folder: %v", stopped, err)
		}
	}
}

func TestATimedCleanupWaitsForWhoWorksThere(t *testing.T) {
	st, repo, wt := trackedTree(t)
	gitIn(t, repo, "merge", "-q", "work")
	talk := filepath.Join(filepath.Dir(repo), "talk.jsonl")
	helper := filepath.Join(filepath.Dir(repo), "talk", "subagents")
	if err := os.MkdirAll(helper, 0o755); err != nil {
		t.Fatal(err)
	}
	writeEarlier(t, filepath.Dir(talk), "talk.jsonl", "")
	writeEarlier(t, helper, "agent-1.jsonl", fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"1","name":"Bash","input":{"command":"cd %s && make"}}]}}`+"\n", time.Now().UTC().Format(time.RFC3339), wt))
	for kind, props := range map[string]map[string]any{
		"pane": {"title": "claude", "runStatus": "running"},
		"turn": {"paneId": "pane", "status": "working", "harness": "claude", "transcriptPath": talk},
	} {
		if _, err := st.Create(t.Context(), kind, kind, props); err != nil {
			t.Fatal(err)
		}
	}
	tree := domain.Ref{Kind: "worktree", ID: "wt-1"}
	if _, err := st.Patch(t.Context(), tree, map[string]any{"autoDelete": true}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(st, nil, nil)
	e.cleanups.schedule(st, "wt-1", time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if !e.StopCleanups(30 * time.Second) {
		t.Fatal("it did not wait")
	}
	rec, err := st.Get(t.Context(), tree)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := time.Parse(time.RFC3339, rec.StringProp("deleteAfter"))
	if _, err := os.Lstat(wt); err != nil || time.Until(next) < 9*time.Minute {
		t.Errorf("the folder: %v, the next try: %v", err, next)
	}
}

// cutOff is a forced removal that stopped after its files were deleted, or before. It gives what
// is on the record.
func cutOff(t *testing.T, st *store.Store, wt string) gittrack.Unfinished {
	t.Helper()
	stop := errors.New("stop here")
	var u gittrack.Unfinished
	if _, err := gittrack.Remove(t.Context(), gittrack.Removal{Worktree: wt, Branch: "work", Base: "main", Name: "wt-1", Force: true, Save: func(saved gittrack.Unfinished) error {
		u = saved
		return stop
	}}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if err := errors.Join(os.Rename(u.Home, u.Aside), os.Remove(filepath.Join(u.Aside, ".git"))); err != nil {
		t.Fatal(err)
	}
	onRecord(t, st, u)
	return u
}

func onRecord(t *testing.T, st *store.Store, saved any) {
	t.Helper()
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "worktree", ID: "wt-1"}, map[string]any{removingProp: saved}); err != nil {
		t.Fatal(err)
	}
}

func TestGoingOnLeavesAnotherWorktreeAlone(t *testing.T) {
	t.Run("at the old path", func(t *testing.T) {
		st, repo, wt := fullTree(t)
		u := cutOff(t, st, wt)
		gitIn(t, repo, "worktree", "add", "-q", "-f", "-f", wt, "work")
		writeEarlier(t, wt, "fresh", "x\n")
		_, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
		if err == nil || !strings.Contains(err.Error(), u.Aside+" is in the way") {
			t.Errorf("got %v", err)
		}
		if got := gitIn(t, wt, "status", "--porcelain"); got != "?? fresh" {
			t.Errorf("the new one says %q", got)
		}
		if _, err := os.Lstat(filepath.Join(u.Aside, "idea.md")); err != nil || record(t, st).StringProp("status") == "removed" {
			t.Errorf("the old one: %v, %v", err, record(t, st).Props)
		}
	})
	t.Run("with the old name in git", func(t *testing.T) {
		st, repo, wt := fullTree(t)
		u := cutOff(t, st, wt)
		if err := os.RemoveAll(u.Admin); err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(t.TempDir(), filepath.Base(wt))
		gitIn(t, repo, "worktree", "add", "-q", other, "work")
		if err := os.Mkdir(wt, 0o755); err != nil { // so that git itself would not be asked
			t.Fatal(err)
		}
		msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
		if err != nil || !strings.Contains(msg, "are left alone") {
			t.Errorf("%q, %v", msg, err)
		}
		if got := gitIn(t, other, "status", "--porcelain", "--branch"); got != "## work" {
			t.Errorf("the other one says %q", got)
		}
	})
}

func TestARecordThatIsOfNoUseDeletesNothing(t *testing.T) {
	st, repo, wt := fullTree(t)
	other := repo + "-other"
	gitIn(t, repo, "worktree", "add", "-q", "-b", "other", other)
	good := cutOff(t, st, wt)
	changed := func(change func(*gittrack.Unfinished)) gittrack.Unfinished {
		u := good
		change(&u)
		return u
	}
	admin := gitIn(t, other, "rev-parse", "--absolute-git-dir")
	for name, saved := range map[string]any{
		"nothing": "", "null": "null", "empty": "{}", "no object": "[1]",
		"aside": changed(func(u *gittrack.Unfinished) { u.Aside = other }),
		"admin": changed(func(u *gittrack.Unfinished) { u.Admin = filepath.Join(repo, ".git") }),
		"repo":  changed(func(u *gittrack.Unfinished) { u.Repo = t.TempDir() }),
	} {
		onRecord(t, st, saved)
		msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
		if err == nil || strings.Contains(err.Error(), "of no use") != (saved != "") || !strings.Contains(err.Error(), gittrack.AsideSuffix+" is.") {
			t.Errorf("%s: %q, %v", name, msg, err)
		}
	}
	// The worktree is there, and the record is about another one whose folder is gone.
	if err := errors.Join(os.WriteFile(filepath.Join(good.Aside, ".git"), []byte("gitdir: "+good.Admin+"\n"), 0o644), os.Rename(good.Aside, wt), os.Rename(other, other+"-moved")); err != nil {
		t.Fatal(err)
	}
	onRecord(t, st, changed(func(u *gittrack.Unfinished) { u.Home, u.Aside, u.Admin = other, other+gittrack.AsideSuffix, admin }))
	if msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", false); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Errorf("%q, %v", msg, err)
	}
	for _, still := range []string{filepath.Join(wt, "idea.md"), admin} {
		if _, err := os.Lstat(still); err != nil {
			t.Error(err)
		}
	}
	if record(t, st).StringProp("status") == "removed" {
		t.Error("the record says removed")
	}
}

func TestGoingOnWithoutTheCopyKeepsWhatOnlyThatHad(t *testing.T) {
	st, repo, wt := fullTree(t)
	u := cutOff(t, st, wt)
	for ref := range u.Kept.Refs {
		gitIn(t, repo, "update-ref", "-d", ref)
	}
	msg, err := CleanupWorktreeNow(t.Context(), st, "wt-1", true)
	if err != nil || !strings.Contains(msg, "somebody deleted the copy") || strings.Contains(msg, "worktree add") || strings.Contains(record(t, st).StringProp("keptCopy"), "worktree add") {
		t.Errorf("%q, %v", msg, err)
	}
	if text, err := os.ReadFile(filepath.Join(wt, "idea.md")); string(text) != "one\ntwo\n" {
		t.Errorf("idea.md: %q, %v", text, err)
	}
	if _, err := os.Lstat(filepath.Join(wt, "old")); err == nil {
		t.Error("a file that is committed is still there")
	}
	gitIn(t, repo, "rev-parse", "--verify", "work")
}

func TestCleanupTakesItsFolderOffTheTrustedOnes(t *testing.T) {
	st, _, wt := trackedTree(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	real := gittrack.Canonical(wt)
	if err := os.WriteFile(file, []byte(`{"trustedWorkspaces":["/mine","`+real+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(t.Context(), domain.TrustedFolderKind, "one", map[string]any{
		"state": domain.TrustAdded, "program": "antigravity", "folder": real, "worktreePath": real, "file": file,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupWorktreeNow(t.Context(), st, record(t, st).ID, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != `{"trustedWorkspaces":["/mine"]}` {
		t.Fatalf("the list: %s", got)
	}
}
