package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

func TestTakeMeThereKeepsTheStepsInAStripThatOnlyWatches(t *testing.T) {
	u := newHub(t, 132, 40)
	u.set("setting", "ui.tasks_unified_checklists", "value", false)
	seededChanges, err := u.st.List(context.Background(), domain.Query{Kind: "change"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range seededChanges { // the seeded ones are not this test's
		if rec.StringProp("state") == domain.ChangeNew {
			u.set("change", rec.ID, "state", domain.ChangeSeen)
		}
	}
	u.add("change", "v9.9.9-1", map[string]any{
		"title": "Lists of your own", "version": "v9.9.9", "state": domain.ChangeNew, "open": "checklists",
		"steps": "N => asks for a name\n => type a name and press enter\ng j => opens the page picker",
	})
	topBar := func() string {
		if w := u.a.reads.shown(); w != nil {
			_ = w.Sync(context.Background())
		}
		u.a.refreshCacheIfNeeded()
		return strings.SplitN(u.screen(), "\n", 2)[0]
	}
	if bar := topBar(); !strings.Contains(bar, "✦ 1") {
		t.Fatalf("the top bar counts the new entry:\n%s", bar)
	}
	u.set("setting", domain.WhatsNewCountSetting, "value", false)
	if bar := topBar(); strings.Contains(bar, "✦") {
		t.Fatalf("%s is off, the count stays:\n%s", domain.WhatsNewCountSetting, bar)
	}

	u.set("setting", domain.WhatsNewStripSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if err := u.a.runAction("ui.change.try", map[string]any{"id": "v9.9.9-1"}); err != nil {
		t.Fatal(err)
	}
	if !u.a.ui.onPage(pageChecklists) || u.a.steps.shown() {
		t.Fatalf("without the strip only the page opens: page %s, strip %v", u.a.ui.currentPage(), u.a.steps.shown())
	}

	u.set("setting", domain.WhatsNewStripSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	if err := u.a.runAction("ui.change.try", map[string]any{"id": "v9.9.9-1"}); err != nil {
		t.Fatal(err)
	}
	if screen := u.screen(); !strings.Contains(screen, "▶ N") || !strings.Contains(screen, "asks for a name") {
		t.Fatalf("the strip shows the steps and waits for the first key:\n%s", screen)
	}
	u.press("N") // the page gets the key: its name box opens
	if !u.a.ui.typing() || u.a.steps.next() != 2 {
		t.Fatalf("N went to the page and ticked its step: typing %v, waiting for step %d", u.a.ui.typing(), u.a.steps.next())
	}
	u.press("g", "j", "esc") // typed into the name: text, not the step
	if u.a.steps.next() != 2 {
		t.Fatalf("typed letters must not tick a step, now waiting for %d", u.a.steps.next())
	}
	u.press("esc", "g", "j")
	if !u.a.steps.finished() {
		t.Fatalf("g j ticks the last step:\n%s", u.screen())
	}
	u.press("esc", "esc", "_")
	if u.a.steps.shown() {
		t.Fatalf("_ closes the strip:\n%s", u.screen())
	}
}

// "Take me there" must open something real for every change in the changelog,
// unless the target page was removed in a later release.
func TestEveryChangelogTargetOpens(t *testing.T) {
	u := newHub(t, 132, 40)
	seen := map[string]bool{}
	for _, entry := range buildinfo.Changelog() {
		for _, c := range entry.Details {
			if c.Open == "" || seen[c.Open] {
				continue
			}
			if removedIn, _, removed := buildinfo.PageRemovedIn(c.Open); removed && buildinfo.Newer(removedIn, entry.Version) {
				continue
			}
			seen[c.Open] = true
			if err := u.a.runAction("ui.page.goto", map[string]any{"page": c.Open}); err != nil {
				t.Errorf("%s: %q opens nothing: %v", entry.Version, c.Open, err)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("no change in the changelog says what to open")
	}
}

func TestTryChangeReportsRemovedPage(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("change", "v0.3.202-removed", map[string]any{
		"title": "Retired showcase", "version": "v0.3.202", "state": domain.ChangeSeen, "open": "prototypes",
	})
	err := u.a.runAction("ui.change.try", map[string]any{"id": "v0.3.202-removed"})
	if err == nil || !strings.Contains(err.Error(), "Prototypes was removed in v0.3.338") {
		t.Fatalf("tryChange on retired page = %v, want removal notice", err)
	}
	if got := newPageSnapshot(u.a).WithPageKeys("v0.3.202", "Prototypes ({page:prototypes})"); got != "Prototypes (removed in v0.3.338)" {
		t.Fatalf("WithPageKeys on retired page = %q", got)
	}
}
