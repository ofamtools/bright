package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/files"
)

func offered(u *hubUI) bool {
	u.press(";")
	defer u.press("esc", "esc")
	return slices.ContainsFunc(u.a.overlayActionItems(u.a.currentFacts()), func(e overlayActionItem) bool { return e.spec.ID == showInFinder })
}

func TestShowInFinderIsThereForWhatHasAPlace(t *testing.T) {
	dir := t.TempDir()
	u := newHub(t, 132, 40)
	u.add("repo", "repo-1", map[string]any{"title": "shop", "path": dir, "defaultBranch": "main"})
	u.add("prompt", "say", map[string]any{"title": "Say hello"})
	for _, c := range []struct {
		ref  domain.Ref
		want bool
	}{{domain.Ref{Kind: "repo", ID: "repo-1"}, true}, {domain.Ref{Kind: "prompt", ID: "say"}, false}} {
		u.a.openRecordShowWithView(c.ref, "")
		u.wantFocused(c.ref.Kind, c.ref.ID)
		if got := offered(u); got != c.want {
			t.Errorf("%s: in the list of actions is %v", c.ref, got)
		}
		u.a.setStatus("", false)
		u.press("g", "F")
		if got := strings.Contains(u.a.ui.statusMsg, filepath.Base(dir)); got != c.want {
			t.Errorf("%s: g F says %q", c.ref, u.a.ui.statusMsg)
		}
	}
}

func TestShowInFinderOnTheFilesPage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a b.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u := newHub(t, 132, 40)
	u.a.switchPage(pageFiles)
	p, _ := u.a.hosted.page(pageFiles)
	p.(*files.Page).SetDir(dir)
	u.press("g", "F")
	if !strings.Contains(u.a.ui.statusMsg, "a b.txt") {
		t.Fatalf("g F says %q", u.a.ui.statusMsg)
	}
}

func TestShowInFinderOnWorkOffersTheChangedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cart.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u := newHub(t, 132, 40)
	u.add("lane", "lane-1", map[string]any{"title": "New cart"})
	u.a.switchPage(pageCoordination)
	u.a.tell(pageCoordination, page.ShowBoards{Boards: []domain.WorkBoard{{Items: []domain.WorkItem{
		{Group: domain.WorkNow, LaneID: "lane-1", Title: "New cart", Path: dir, Changed: []string{"cart.go"}, ChangedN: 1},
	}}}})
	u.press("g", "F")
	if got := u.choices(); len(got) != 2 || got[0].ID != dir || got[1].Label != "cart.go" {
		t.Fatalf("offers %+v", got)
	}
	u.press("down", "enter")
	if !strings.Contains(u.a.ui.statusMsg, "cart.go") {
		t.Fatalf("says %q", u.a.ui.statusMsg)
	}
}

// Nothing else may sit on its key, or begin with it.
func TestShowInFinderKeyIsFree(t *testing.T) {
	u := newHub(t, 132, 40)
	found := false
	for _, b := range u.a.keymap.AllBindings() {
		if b.Action == showInFinder {
			found = true
		} else if b.Key == "g F" || strings.HasPrefix(b.Key, "g F ") || b.Key == "g" {
			t.Errorf("%s has %q in %s", b.Action, b.Key, b.Mode)
		}
	}
	if !found {
		t.Error("Show in Finder has no key")
	}
}
