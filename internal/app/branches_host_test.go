package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// newBranches is a repo with a branch of two commits on main, and work that is not saved.
func newBranches(t *testing.T) (u *hubUI, repo string) {
	t.Helper()
	u, repo = newDirty(t)
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("checkout", "-qb", "feat/pay")
	git("commit", "-qam", "change the cart")
	git("add", ".")
	git("commit", "-qm", "add the payment")
	u.set("worktree", "w", "branch", "feat/pay")
	return u, repo
}

func TestBranchesPageShowsWhatIsBetweenTwoPins(t *testing.T) {
	u, _ := newBranches(t)
	u.press("g", "G")
	u.waitFor("add the payment")
	u.waitFor("pay.go")
	facts := func() map[string]string { f, _ := u.a.hostedFacts(); return f.Extra }

	u.press("h", "h") // to the fork point
	if text := u.line("On "); !strings.Contains(text, "start") {
		t.Errorf("h goes back in time, on this line and then on main: %s", text)
	}
	u.press("space", "j", "$")
	u.waitFor("COMMITS 2")
	u.waitFor("cart.go")
	u.press("space")
	if facts()["locked"] != "true" {
		t.Fatalf("a second pin holds the range\n%s", u.screen())
	}
	u.press("tab", "j", "enter")
	u.waitFor("+ more")
	if f := facts()["file"]; f != "menu.go" {
		t.Errorf("the keys are in the list of files, on %q", f)
	}
	u.press("esc", "esc", "esc")
	if facts()["locked"] != "" || strings.Contains(u.screen(), "pin 1") {
		t.Errorf("esc goes back one step at a time\n%s", u.screen())
	}
}

func TestBranchesPageFindsAndTurnsAround(t *testing.T) {
	u, _ := newBranches(t)
	u.press("g", "G")
	u.waitFor("add the payment")
	u.press("/")
	u.typed("start")
	u.press("enter")
	if text := u.line("On "); !strings.Contains(text, "start") {
		t.Errorf("/ goes to the commit: %s", text)
	}
	u.press("~")
	u.waitFor("◂ newer")
	if v := u.a.ui.settingString(domain.BranchesDirectionSetting, ""); v != domain.NewestLeft {
		t.Errorf("the direction is %q, want it kept", v)
	}
	u.press("'", "h")
	if text := u.line("On "); !strings.Contains(text, "HEAD") {
		t.Errorf("' and h go to HEAD: %s", text)
	}
}

// newClipboard stands in for the clipboard: PATH has only git and a pbcopy that writes to a file, so
// the real one is out of reach.
func newClipboard(t *testing.T) (copied func(old string) string) {
	t.Helper()
	bin := t.TempDir()
	file := filepath.Join(bin, "clipboard")
	git, err := exec.LookPath("git")
	if err == nil {
		err = os.Symlink(git, filepath.Join(bin, "git"))
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(bin, "pbcopy"), []byte("#!/bin/sh\n/bin/cat > '"+file+".new' && /bin/mv '"+file+".new' '"+file+"'\n"), 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("MABUCHII_NO_EXEC", "0")
	return func(old string) string {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if text, err := os.ReadFile(file); err == nil && string(text) != old {
				return string(text)
			}
		}
		t.Fatal("nothing was copied")
		return ""
	}
}

func TestBranchesPageCopiesTheCommandAndTheFiles(t *testing.T) {
	u, _ := newBranches(t)
	u.press("g", "G")
	u.waitFor("add the payment")
	u.press("h", "h", "space", "j", "$")
	u.waitFor("cart.go")
	copied := newClipboard(t)

	u.press("y", "g")
	command := copied("")
	if command != "git diff --name-status main...feat/pay" || !strings.Contains(u.screen(), "$ "+command) {
		t.Errorf("y g copied %q, want the command on the page\n%s", command, u.screen())
	}
	u.press("y", "f")
	if names := copied(command); names != "cart.go\nmenu.go\npay.go" {
		t.Errorf("y f copied %q", names)
	}
}

func TestBranchesPageIsOptional(t *testing.T) {
	u, _ := newBranches(t)
	u.set("setting", domain.BranchesPageSetting, "value", false)
	u.press("g", "G")
	if u.a.ui.onPage(pageBranches) {
		t.Errorf("off means that the page is gone\n%s", u.screen())
	}
	rows, _ := domain.ListedPages(nil, func(setting string) bool { return u.a.ui.settingBool(setting, true) })
	for _, row := range rows {
		if row.ID == "branches" {
			t.Error("the page has no row in the list then")
		}
	}
}
