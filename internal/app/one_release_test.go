package app

import (
	"strings"
	"testing"

	"bright/internal/domain"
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
	if rec, _ := u.a.storedRecord(domain.Ref{Kind: "setting", ID: "ui.whatsnew_count"}); rec.BoolProp("value") {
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
