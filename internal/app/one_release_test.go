package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Enter on Releases opens the page of the release, and a setting that it brought is changed there. The
// way back leads to the release that was shown. Without the setting it is as before.
func TestEnterOpensThePageOfARelease(t *testing.T) {
	u := newHub(t, 140, 44)
	u.add("repo", "r", map[string]any{"title": "bright"})
	for id, clock := range map[string]string{"v0.3.90": "08", "v0.3.89": "07"} {
		u.add("release", id, map[string]any{"title": id, "version": id, "state": "out", "repoId": "r", "releasedAt": "2026-12-25T" + clock + ":00:00Z", "brings": "new setting · What's New Count · ui.whatsnew_count · on"})
	}
	ref := domain.Ref{Kind: "release", ID: "v0.3.90"}
	enter := func() {
		t.Helper()
		u.a.refreshCacheIfNeeded()
		u.a.openReleases()
		u.press("enter", "j", "enter")
	}

	enter()
	if !u.a.ui.onPage(pageRelease) || u.a.shownRelease() != ref {
		t.Fatalf("enter opens its page:\n%s", u.screen())
	}
	for range 30 {
		if strings.Contains(u.line("▌"), "What's New Count") {
			break
		}
		u.press("j")
	}
	u.press("space")
	u.a.refreshCacheIfNeeded()
	if rec, _ := u.a.lib.storedRecord(domain.Ref{Kind: "setting", ID: "ui.whatsnew_count"}); rec.BoolProp("value") {
		t.Fatalf("space sets the next choice:\n%s", u.screen())
	}
	u.press("enter") // Config
	u.press("ctrl+o")
	if !u.a.ui.onPage(pageRelease) || u.a.shownRelease() != ref || !strings.Contains(u.line("▌"), "What's New Count") {
		t.Fatalf("the way back leads to the same row:\n%s", u.screen())
	}
	u.press("J")
	if u.a.shownRelease().ID != "v0.3.89" {
		t.Fatalf("J is the older release:\n%s", u.screen())
	}
	u.press("esc")
	if !u.a.ui.onPage(pageReleases) {
		t.Fatalf("esc shows all releases:\n%s", u.screen())
	}

	u.set("setting", domain.WhatsNewReleaseSetting, "value", false)
	enter()
	if !u.a.ui.onPage(pageShow) {
		t.Fatalf("%s is off, so enter opens the record:\n%s", domain.WhatsNewReleaseSetting, u.screen())
	}
}

// Esc leads back to the row of the release that was shown, also when a search found it among the old ones,
// when others came meanwhile, and when J went on to another one. One that is gone leaves the cursor near.
func TestEscLeadsBackToTheReleaseThatWasShown(t *testing.T) {
	u := newHub(t, 140, 44)
	u.add("repo", "r", map[string]any{"title": "bright"})
	release := func(id, day string) {
		u.add("release", id, map[string]any{"title": id, "version": id, "summary": "Brings " + id, "state": "out", "repoId": "r", "releasedAt": "2026-11-" + day + "T08:00:00Z"})
	}
	for id, day := range map[string]string{"v0.3.1": "01", "v0.3.2": "02", "v0.3.3": "03", "v0.3.4": "04"} {
		release(id, day)
	}
	press := func(keys ...string) { // each one after a picture, as the owner sees it
		for _, key := range keys {
			u.press(key)
			u.screen()
		}
	}
	back := func(from, to string) {
		t.Helper()
		if !u.a.ui.onPage(pageRelease) || u.a.shownRelease().ID != from {
			t.Fatalf("not on the page of %s:\n%s", from, u.screen())
		}
		press("esc")
		u.a.refreshCacheIfNeeded()
		if f, _ := u.a.factsOf(pageReleases); !u.a.ui.onPage(pageReleases) || f.Focused.ID != to {
			t.Errorf("esc from %s is on %q, not %s:\n%s", from, f.Focused.ID, to, u.screen())
		}
	}
	u.a.refreshCacheIfNeeded()
	u.a.openReleases()
	u.screen()
	press("/", "0", ".", "3", ".", "2", "enter", "j", "enter")
	back("v0.3.2", "v0.3.2")

	press("enter")
	release("v0.3.5", "05")
	back("v0.3.2", "v0.3.2")

	press("enter", "J")
	back("v0.3.1", "v0.3.1")

	press("k", "enter")
	if err := u.a.store.Delete(t.Context(), domain.Ref{Kind: "release", ID: "v0.3.2"}); err != nil {
		t.Fatal(err)
	}
	back("v0.3.2", "v0.3.1")
}
