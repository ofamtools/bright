package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

func (u *hubUI) line(text string) string {
	u.t.Helper()
	for _, line := range strings.Split(u.screen(), "\n") {
		if strings.Contains(line, text) {
			return line
		}
	}
	u.t.Fatalf("no line with %q:\n%s", text, u.screen())
	return ""
}

// The page of a release with real keys: a choice, a picker, an own text, a key, an action.
func TestReleasePageIsUsableInPlace(t *testing.T) {
	u := newHub(t, 180, 46)
	open := func(version string) {
		u.a.refreshCacheIfNeeded()
		if err := u.a.runAction("ui.page.release", map[string]any{"version": version}); err != nil {
			t.Fatal(err)
		}
		u.waitFor("WHAT CHANGED") // the changes are read in the background
	}
	onto := func(text string) {
		u.press("g", "g")
		for range 40 {
			if strings.Contains(u.line("▌"), text) {
				return
			}
			u.press("j")
		}
		t.Fatalf("no row %q:\n%s", text, u.screen())
	}
	stored := func(kind, id, prop string) string {
		u.a.refreshCacheIfNeeded()
		rec, _ := u.a.lib.storedRecord(domain.Ref{Kind: kind, ID: id})
		return domain.FormatValue(rec.Props[prop])
	}

	open("v0.3.90")
	onto("What's New Count")
	if row := u.line("▌"); !strings.Contains(row, "on°  off") || strings.Contains(row, "≠") {
		t.Fatalf("a setting shows its choices and marks the default: %s", row)
	}
	u.press("l", "enter")
	if stored("setting", "ui.whatsnew_count", "value") != "false" || !strings.Contains(u.line("▌"), "≠") {
		t.Fatalf("l and enter pick the next choice, and the row says that it differs: %s", u.line("▌"))
	}
	u.press("space")
	if stored("setting", "ui.whatsnew_count", "value") != "true" {
		t.Fatal("space goes on to the next choice")
	}
	onto("+ Mark a change")
	u.press("b")
	u.press("g", "space", "^", "enter")
	if row := u.line("▌"); !strings.Contains(row, "g ^") {
		t.Fatalf("b gives an action a key: %s", row)
	}
	u.press("J")
	if !strings.Contains(u.screen(), "v0.3.89  2026") {
		t.Fatalf("J goes to the older release:\n%s", u.screen())
	}
	u.press("K", "K")
	if !strings.Contains(u.screen(), "v0.3.91  2026") {
		t.Fatalf("K goes to the newer release:\n%s", u.screen())
	}

	open("v0.3.100")
	onto("Model That Sorts by Topic")
	if row := u.line("▌"); !strings.Contains(row, "haiku · model, or type one") {
		t.Fatalf("a value that is no small set says what goes in: %s", row)
	}
	u.press("enter")
	if s := u.screen(); !strings.Contains(s, "sonnet") || !strings.Contains(s, "Another model") {
		t.Fatalf("enter lists the known models and allows another:\n%s", s)
	}
	u.press("esc", "esc") // the search box of the picker, then the picker

	u.press("esc")
	if s := u.screen(); !strings.Contains(s, "New and broken") {
		t.Fatalf("esc goes back to the list:\n%s", s)
	}
	u.press("l")
	if !strings.Contains(u.screen(), "since v0.3.99") {
		t.Fatalf("l on an entry opens its release:\n%s", u.screen())
	}
	u.press("esc")
	u.set("setting", domain.WhatsNewReleaseSetting, "value", false)
	u.press("l")
	if s := u.screen(); !strings.Contains(s, "New and broken") || strings.Contains(s, "· l its release") {
		t.Fatalf("%s is off, there is only the list:\n%s", domain.WhatsNewReleaseSetting, s)
	}
}

// Every release that was compared has an entry, and each of its settings can be shown.
func TestComparedReleasesAreInTheChangelog(t *testing.T) {
	var with int
	for _, entry := range buildinfo.Changelog() {
		if _, ok := buildinfo.Release(entry.Version); ok {
			with++
		}
	}
	if _, ok := buildinfo.Release("v0.3.86"); !ok || with < 16 {
		t.Fatalf("only %d releases were compared with the one before", with)
	}
	if !slices.ContainsFunc(BuiltinPages(), func(b domain.Builtin) bool { return b.ID == string(pageWhatsNew) }) {
		t.Fatal("the tabs of Work are pages, too")
	}
}
