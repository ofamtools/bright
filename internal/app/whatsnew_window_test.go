package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// The daemon updates first and makes the entries, while an open window still runs its older
// version. The list says where that version is, and never offers what the window lacks.
func TestWhatsNewSaysWhichReleasesThisWindowLacks(t *testing.T) {
	u := newHub(t, 132, 40)
	for _, rec := range u.a.search.findRecords("change", "") {
		if _, err := u.st.SetProperty(t.Context(), rec.Ref(), "archived", true); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []string{"v9.0.4", "v9.0.3", "v9.0.2", "v9.0.1"} {
		u.add("change", v+"-1", map[string]any{"title": "Change of " + v, "version": v, "state": domain.ChangeNew, "open": "checklists"})
	}
	running := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = running })
	list := func(version string) string {
		buildinfo.Version = version
		u.a.refreshCacheIfNeeded()
		if err := u.a.runAction("ui.page.whatsnew", nil); err != nil {
			t.Fatal(err)
		}
		return u.screen()
	}
	const border, here = "You are on v9.0.2 · 2 newer releases above, 2 changes · g U to update", "you are here"

	screen := list("v9.0.2")
	at := strings.Index(screen, border)
	if at < 0 || strings.Index(screen, "Change of v9.0.3") > at || strings.Index(screen, "Change of v9.0.2") < at || strings.Count(screen, "after update") != 2 {
		t.Fatalf("the line stands between v9.0.3 and v9.0.2:\n%s", screen)
	}
	const badge = "NEW IN v9.0.4 · pending update"
	if !strings.Contains(screen[:at], badge) || strings.Contains(screen, "NEW IN v9.0.2") {
		t.Fatalf("only what the update brings has the badge:\n%s", screen)
	}
	u.set("setting", domain.WhatsNewIncomingSetting, "value", false)
	if plain := list("v9.0.2"); strings.Contains(plain, "NEW IN") || strings.Count(plain, "after update") != 2 {
		t.Fatalf("%s is off, no badge:\n%s", domain.WhatsNewIncomingSetting, plain)
	}
	u.set("setting", domain.WhatsNewIncomingSetting, "value", true)
	if !strings.Contains(screen[at:], "v9.0.2  "+" "+here) || !strings.Contains(screen, "you're running v9.0.2 · 2 newer") {
		t.Fatalf("the heading and the top line name the version that runs:\n%s", screen)
	}

	state := func(id string) string {
		rec, _ := u.a.lib.storedRecord(domain.Ref{Kind: "change", ID: id})
		return rec.StringProp("state")
	}
	u.press("g", "g", "enter", "j", "j") // opens the newest entry and reads on
	u.a.refreshCacheIfNeeded()
	if state("v9.0.4-1") != domain.ChangeNew || state("v9.0.3-1") != domain.ChangeNew || state("v9.0.2-1") != domain.ChangeSeen {
		t.Fatalf("only what the running app has becomes seen: %s, %s, %s", state("v9.0.4-1"), state("v9.0.3-1"), state("v9.0.2-1"))
	}
	u.press("g", "g", "t", "y")
	if !u.a.ui.onPage(pageWhatsNew) || !strings.Contains(u.screen(), "Update Mabuchii now") || !strings.Contains(u.screen(), "Panes keep running.") {
		t.Fatalf("t y on a newer entry offers the update instead of going there:\n%s", u.screen())
	}
	u.press("esc", "esc", "esc")
	if err := u.a.runAction("ui.change.try", map[string]any{"id": "v9.0.4-1"}); err == nil {
		t.Fatal("the action says so too, from the palette or an agent")
	}

	if screen := list("v9.0.4"); strings.Contains(screen, "You are on") || !strings.Contains(screen, here) {
		t.Fatalf("the newest release has the badge and no line:\n%s", screen)
	}
	if screen := list("dev"); strings.Contains(screen, "You are on") || strings.Contains(screen, here) || strings.Contains(screen, "you're running") {
		t.Fatalf("a development build has no place in the list:\n%s", screen)
	}
	u.set("setting", domain.WhatsNewHereSetting, "value", false)
	if screen := list("v9.0.2"); strings.Contains(screen, "You are on") || strings.Contains(screen, here) || strings.Contains(screen, "after update") {
		t.Fatalf("%s is off, the list looks as before:\n%s", domain.WhatsNewHereSetting, screen)
	}
}
