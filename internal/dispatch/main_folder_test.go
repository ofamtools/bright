package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// behindLab is a repo that is released from another folder, while a file in the main one is not saved.
type behindLab struct {
	*branchLab
	keeper *mainFolderKeeper
	owner  bool
}

func newBehindLab(t *testing.T) *behindLab {
	l := &behindLab{branchLab: newBranchLab(t)}
	l.d.SetOwner(func() bool { return l.owner })
	l.keeper = newMainFolderKeeper(l.d, l.st)
	l.edit()
	return l
}

func (l *behindLab) edit() {
	path, old := filepath.Join(l.repo, "list"), time.Now().Add(-time.Hour)
	if err := os.WriteFile(path, []byte("unsaved\n"), 0o644); err != nil {
		l.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		l.Fatal(err)
	}
}

// release changes the same file on origin, moves the main folder on as the last step does, and lets
// the keeper look. It gives back the answer.
func (l *behindLab) release(text string) string {
	l.Helper()
	folder := filepath.Join(l.dir, "release")
	l.git(l.repo, "worktree", "add", "-q", "--detach", folder, "origin/main")
	if err := os.WriteFile(filepath.Join(folder, "list"), []byte(text), 0o644); err != nil {
		l.Fatal(err)
	}
	l.git(folder, "commit", "-qam", text)
	l.git(folder, "push", "-q", "origin", "HEAD:main")
	l.git(l.repo, "worktree", "remove", folder)
	_, message := l.do("repo.move_on", map[string]any{})
	l.look()
	return message
}

func (l *behindLab) look() {
	l.Helper()
	if err := l.keeper.round(l.keeper.life); err != nil {
		l.Fatal(err)
	}
}

// asked are the decisions that wait, and how many there were at all.
func (l *behindLab) asked() (open []domain.Record, all int) {
	recs, err := l.st.List(l.Context(), domain.Query{Kind: "decision"})
	if err != nil {
		l.Fatal(err)
	}
	for _, rec := range recs {
		if domain.NeedsAnswer(rec) {
			open = append(open, rec)
		}
	}
	return open, len(recs)
}

func (l *behindLab) answer(owner bool, choice string) (Result, error) {
	l.Helper()
	open, _ := l.asked()
	if len(open) != 1 {
		l.Fatalf("%d decisions wait", len(open))
	}
	l.owner = owner
	defer func() { l.owner = false }()
	return l.d.Execute(l.Context(), "decision.answer", map[string]any{"id": open[0].ID, "answer": choice})
}

func TestTheOwnerHearsOnceOfAMainFolderThatIsStuck(t *testing.T) {
	l := newBehindLab(t)
	if message := l.release("two\n"); !strings.Contains(message, "was not moved on: 1 unsaved file") {
		t.Error(message)
	}
	l.release("three\n")
	open, all := l.asked()
	if all != 1 || len(open) != 1 {
		t.Fatalf("asked %d times", all)
	}
	for _, want := range []string{"2 commits behind origin/main", "- `list`, since ", "by: not known"} {
		if details := open[0].StringProp("details"); !strings.Contains(details, want) {
			t.Errorf("no %q in\n%s", want, details)
		}
	}
	if _, err := l.answer(true, domain.MainFolderStays); err != nil {
		t.Fatal(err)
	}
	l.release("four\n")
	if _, all = l.asked(); all != 1 {
		t.Fatal("asked again after the owner left it")
	}
	// Up to date once, by hand, and stuck again.
	l.git(l.repo, "checkout", "-q", "list")
	l.release("five\n")
	l.edit()
	l.release("six\n")
	if open, all = l.asked(); all != 2 || len(open) != 1 {
		t.Fatalf("%d open of %d", len(open), all)
	}
	l.git(l.repo, "checkout", "-q", "list")
	if message := l.release("seven\n"); !strings.Contains(message, "is at the newest main") {
		t.Error(message)
	}
	if open, _ = l.asked(); len(open) != 0 {
		t.Error("the question stays after the folder is up to date")
	}
}

func TestOnlyTheOwnerHasTheWorkSaved(t *testing.T) {
	l := newBehindLab(t)
	l.release("two\n")
	if _, err := l.answer(false, domain.MainFolderSaves); err == nil {
		t.Error("an agent could choose it")
	}
	l.look()
	res, err := l.answer(true, domain.MainFolderSaves)
	if err != nil {
		t.Fatal(err)
	}
	_, branch, _ := strings.Cut(res.Message, "on the branch ")
	if got := l.git(l.repo, "show", branch+":list"); got != "unsaved" || l.git(l.repo, "status", "--porcelain") != "" {
		t.Errorf("%s: %q", res.Message, got)
	}
	if l.git(l.repo, "rev-parse", "main") != l.git(l.bare, "rev-parse", "main") || l.git(l.bare, "branch", "--list") != "* main" {
		t.Error("the folder is not at the newest main, or more than that was pushed")
	}
	l.look()
	if open, all := l.asked(); len(open) != 0 || all != 1 {
		t.Errorf("%d open of %d", len(open), all)
	}
}

func TestTheNoticeCanBeOff(t *testing.T) {
	l := newBehindLab(t)
	l.release("two\n")
	if _, err := l.st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.MainFolderNoticeSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	l.look()
	l.release("three\n")
	if open, all := l.asked(); len(open) != 0 || all != 1 {
		t.Errorf("%d open of %d", len(open), all)
	}
}

func TestWhatOnlyGitCanSeeIsSaidToo(t *testing.T) {
	l := newBehindLab(t)
	l.git(l.repo, "update-index", "--assume-unchanged", "list")
	l.release("two\n")
	open, _ := l.asked()
	if len(open) != 1 || !strings.Contains(open[0].StringProp("details"), "files that git does not look after here: list") {
		t.Errorf("%v", open)
	}
	if _, err := l.answer(true, domain.MainFolderSaves); err == nil || !strings.Contains(err.Error(), "list") {
		t.Error(err)
	}
	if open, _ = l.asked(); len(open) != 1 {
		t.Error("the question is gone, and the folder was not moved on")
	}
}
