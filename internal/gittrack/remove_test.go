package gittrack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (l *lab) text(path ...string) string {
	l.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		l.Fatal(err)
	}
	return string(data)
}

// refused says that a removal gave this reason and left the worktree as it was.
func (l *lab) refused(wt string, err error, reason string) {
	l.Helper()
	if err == nil || !strings.Contains(err.Error(), reason) {
		l.Errorf("got %v, want %q", err, reason)
	}
	if _, serr := os.Stat(filepath.Join(wt, ".git")); serr != nil {
		l.Fatalf("the worktree is not as it was: %v", serr)
	}
	if list := l.git(l.repo, "worktree", "list", "--porcelain"); strings.Contains(list, "Mabuchii is removing") || strings.Contains(list, "prunable") {
		l.Errorf("git has it as\n%s", list)
	}
}

func TestAFileWrittenAfterTheCopyStopsTheRemoval(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	l.put(wt, "new", "1")
	// Git runs this hook when the names of the copy are written: the files are copied by then.
	hooks := filepath.Join(l.dir, "hooks")
	if err := os.Mkdir(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = committed ] && echo late > '%s/late'\nexit 0\n", wt)
	if err := os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "config", "core.hooksPath", hooks)
	_, err := l.remove(wt, "work")
	l.refused(wt, err, "late changed")
	if got := l.text(wt, "late"); got != "late\n" {
		t.Errorf("the late file has %q", got)
	}
}

func TestWhatIsWrittenAtTheLastMomentStaysOnDisk(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	l.put(wt, "new", "1")
	l.put(wt, "open", "1")
	k, err := openKeeper(t.Context(), wt, "work", "main")
	if err != nil {
		t.Fatal(err)
	}
	before, err := k.read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	kept, err := k.keep(t.Context(), before, "wt-1")
	if err != nil {
		t.Fatal(err)
	}
	aside, err := k.moveAside(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(aside.same(t.Context(), before), aside.unlink(t.Context(), before)); err != nil {
		t.Fatal(err)
	}
	// Programs that have the folder as their working folder, and one that knows it by name.
	l.put(wt+AsideSuffix, "late", "late")
	l.put(wt+AsideSuffix, "open", "more")
	if err := os.Mkdir(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	l.put(wt, "again", "again")

	kept, err = aside.delete(t.Context(), before.disk, before.tips.branch, kept)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.text(wt+AsideSuffix, "late") + l.text(wt+AsideSuffix, "open") + l.text(wt, "again"); got != "latemoreagain" {
		t.Errorf("on disk is %q", got)
	}
	if _, err := os.Stat(filepath.Join(wt+AsideSuffix, "new")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that was copied is still there: %v", err)
	}
	if notes := strings.Join(kept.Notes, "\n"); !strings.Contains(notes, "late, open") || !strings.Contains(notes, "still files in "+wt+",") {
		t.Errorf("the notes are\n%s", notes)
	}
}

func TestARemovalThatGoesOnLeavesWhatIsInNoCopy(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, ".gitignore", "build/")
	l.commit(l.repo, ".gitattributes", "*.bat text eol=crlf")
	l.commit(l.repo, "committed.bat", "1")
	wt := l.tree("work")
	l.put(wt, "new", "1")
	l.put(wt, "open", "1")
	if err := os.Mkdir(filepath.Join(wt, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.put(wt, "build/out", "1")
	stop := errors.New("stop here")
	var u Unfinished
	_, err := Remove(t.Context(), Removal{Worktree: wt, Branch: "work", Base: "main", Name: "wt-1", Force: true, Save: func(saved Unfinished) error {
		u = saved
		return stop
	}})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	l.git(l.repo, "worktree", "lock", "--reason", lockReason, wt)
	if err := errors.Join(os.Rename(u.Home, u.Aside), os.Remove(filepath.Join(u.Aside, ".git")), os.Remove(filepath.Join(u.Aside, "readme"))); err != nil {
		t.Fatal(err)
	}
	l.put(u.Aside, "open", "2")
	l.put(u.Aside, "late", "1")
	if err := os.Mkdir(filepath.Join(u.Aside, "build", "more"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.put(u.Aside, "build/more/late", "1")
	back, kept, err := Resume(t.Context(), u)
	if back || err != nil {
		t.Fatalf("back %v, %v", back, err)
	}
	if notes := strings.Join(kept.Notes, "\n"); !strings.Contains(notes, "still in "+wt) || !strings.HasSuffix(notes, ": build/more/late, build/out, late, open") {
		t.Errorf("the notes are\n%s", notes)
	}
	if left, _ := os.ReadDir(wt); len(left) != 3 {
		t.Errorf("left are %v", left)
	}
}

func TestALockAndAFolderInTheWayRefuseBeforeTheCopy(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	l.put(wt, "new", "1")
	l.git(l.repo, "worktree", "lock", "--reason", "on a stick", wt)
	_, err := l.remove(wt, "work")
	l.refused(wt, err, "is locked (on a stick). To unlock it: git -C "+l.repo+" worktree unlock "+wt)
	l.git(l.repo, "worktree", "unlock", wt)
	if err := os.Mkdir(wt+AsideSuffix, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = l.remove(wt, "work")
	l.refused(wt, err, "in the way")
	if got := l.git(l.repo, "for-each-ref", KeptRefs); got != "" {
		t.Errorf("a copy was left: %s", got)
	}
}

func TestAReposOwnReposInIgnoredFolders(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, ".gitignore", "cache/")
	wt := l.tree("work")
	inner := filepath.Join(wt, "cache", "lib")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(inner, "init", "-q")
	l.commit(inner, "a", "1")
	_, err := Remove(t.Context(), Removal{Worktree: wt, Branch: "work", Base: "main", Name: "wt-1"})
	l.refused(wt, err, "cache/lib")
	kept, err := l.remove(wt, "work")
	if err != nil || !strings.Contains(strings.Join(kept.Notes, "\n"), "no copy has their commits: cache/lib") {
		t.Errorf("%+v, %v", kept, err)
	}
}

func TestAnotherSpellingIsTheSameFolder(t *testing.T) {
	l := newLab(t)
	wt := l.tree("caf\u00e9")
	other := filepath.Join(l.dir, "CAFE\u0301")
	if !sameFolder(wt, other) {
		t.Skip("here these are two folders")
	}
	l.put(wt, "new", "1")
	if kept, err := l.remove(other, "caf\u00e9"); err != nil || kept.What.Files != 1 {
		t.Errorf("%+v, %v", kept, err)
	}
	if _, err := os.Lstat(wt); err == nil {
		t.Error("it is still there")
	}
}

func TestSubmodulesStopTheRemoval(t *testing.T) {
	l := newLab(t)
	lib := filepath.Join(l.dir, "lib")
	if err := os.Mkdir(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(lib, "init", "-qb", "main")
	l.commit(lib, "a", "1")
	l.git(l.repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	l.git(l.repo, "commit", "-qm", "lib")

	// Not fetched, but somebody put a file there. Git says nothing of it.
	wt := l.tree("work")
	l.put(filepath.Join(wt, "lib"), "mine", "1")
	_, err := l.remove(wt, "work")
	l.refused(wt, err, "lib is a submodule and has files")
	if err := os.Remove(filepath.Join(wt, "lib", "mine")); err != nil {
		t.Fatal(err)
	}

	l.git(wt, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	l.commit(filepath.Join(wt, "lib"), "b", "2")
	_, err = l.remove(wt, "work")
	l.refused(wt, err, "submodule")

	empty := l.tree("empty")
	if _, err := l.remove(empty, "empty"); err != nil {
		t.Errorf("a submodule that was not fetched: %v", err)
	}
}

func TestFilesAndFoldersThatChangedPlacesComeBack(t *testing.T) {
	l := newLab(t)
	for _, dir := range []string{"folder", "linked"} {
		if err := os.Mkdir(filepath.Join(l.repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l.commit(l.repo, "file", "old")
	l.commit(l.repo, "folder/a", "old")
	l.commit(l.repo, "linked/readme", "old")
	wt := l.tree("work")
	at := func(name string) string { return filepath.Join(wt, name) }
	err := errors.Join(
		os.Remove(at("file")), os.Mkdir(at("file"), 0o755),
		os.RemoveAll(at("folder")), os.RemoveAll(at("linked")), os.Symlink(".", at("linked")))
	if err != nil {
		t.Fatal(err)
	}
	l.put(wt, "file/inside", "new")
	l.put(wt, "folder", "now a file")
	kept, err := l.remove(wt, "work")
	if err != nil {
		t.Fatal(err)
	}
	got := l.back(wt, kept)
	if l.text(got, "file/inside") != "new" || l.text(got, "folder") != "now a file" {
		t.Error("the files are not as they were")
	}
	if to, err := os.Readlink(filepath.Join(got, "linked")); to != "." {
		t.Errorf("the link goes to %q, %v", to, err)
	}
}

func TestWithoutForceNothingUnsavedGoes(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "config", "old")
	plain := func(wt, branch string) error {
		_, err := Remove(t.Context(), Removal{Worktree: wt, Branch: branch, Base: "main", Name: "wt-1"})
		return err
	}
	loose := l.tree("loose")
	l.git(loose, "checkout", "-q", "--detach")
	l.commit(loose, "c", "3")
	l.refused(loose, plain(loose, "loose"), "not merged")

	for _, flag := range []string{"--skip-worktree", "--assume-unchanged"} {
		wt := l.tree("flag" + flag)
		l.git(wt, "update-index", flag, "config")
		l.put(wt, "config", "mine")
		l.refused(wt, plain(wt, "flag"+flag), "dirty")
		l.put(wt, "config", "old\n")
		if err := plain(wt, "flag"+flag); err != nil {
			t.Errorf("with %s and no change: %v", flag, err)
		}
	}
	clean := l.tree("clean")
	if err := plain(clean, "clean"); err != nil {
		t.Error(err)
	}
	if got := l.git(l.repo, "branch", "--list", "clean"); got != "" {
		t.Errorf("the branch is still there: %s", got)
	}
}

func TestManyNewFilesAreReadInTime(t *testing.T) {
	l := newLab(t)
	wt := l.tree("work")
	for i := range 1000 {
		l.put(wt, fmt.Sprintf("new %d", i), fmt.Sprintf("%d\nlast", i))
	}
	start := time.Now()
	u, err := WhatIsUnsaved(t.Context(), wt, "work", "main")
	if err != nil || u.Files != 1000 || u.Added != 2000 {
		t.Fatalf("%+v, %v", u, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("to count took %s, and the question waits 3s", took)
	}
	start = time.Now()
	if _, err := l.remove(wt, "work"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("to remove took %s", took)
	}
}

func TestTheWayBackWorksAndSaysWhatDiffers(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, ".gitattributes", "*.bat text eol=crlf\n")
	wt := filepath.Join(l.dir, "my work")
	l.git(l.repo, "worktree", "add", "-q", "-b", "work", wt)
	if err := os.Mkdir(wt+"-kept", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(wt, "nothing"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(wt, "checkout", "-q", "--detach")
	l.commit(wt, "c", "3")
	l.put(wt, "run.bat", "a\nb\n")
	l.git(wt, "add", "run.bat")
	kept, err := l.remove(wt, "work")
	if err != nil {
		t.Fatal(err)
	}
	if kept.What.Empty != 1 {
		t.Errorf("empty folders: %d", kept.What.Empty)
	}
	l.back(wt, kept)
	if l.text(wt+"-kept-2", "run.bat") != "a\r\nb\r\n" {
		t.Error("the test does not test what it should: git did not change the line ends")
	}
	l.git(l.repo, "rev-parse", "--verify", "refs/heads/my-work-kept")
	notes := strings.Join(kept.Notes, "\n")
	for _, want := range []string{"git changes run.bat", "show " + kept.Ref + "/files:run.bat", kept.Ref + "/files^2"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not say %q:\n%s", want, notes)
		}
	}
}

func TestSettingsOfTheRepoDoNotHideAChange(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "a", "old")
	wt := l.tree("work")
	asked := filepath.Join(l.dir, "asked")
	monitor := filepath.Join(l.dir, "monitor")
	if err := os.WriteFile(monitor, []byte("#!/bin/sh\ntouch '"+asked+"'\nprintf 'token\\0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "config", "core.fsmonitor", monitor)
	l.git(l.repo, "config", "core.fileMode", "false")
	l.git(wt, "status")
	_ = os.Remove(asked)
	l.put(wt, "a", "new")
	kept, err := l.remove(wt, "work")
	if err != nil || kept.What.Files != 1 {
		t.Fatalf("%+v, %v", kept, err)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("git asked the program that watches the files")
	}
	if notes := strings.Join(kept.Notes, "\n"); !strings.Contains(notes, "core.fileMode") {
		t.Errorf("the notes are\n%s", notes)
	}
}
