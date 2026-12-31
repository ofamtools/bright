package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

// runningRelease makes this test run as a release.
func runningRelease(t *testing.T, version string) buildinfo.Info {
	t.Helper()
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	buildinfo.Version = version
	return buildinfo.Current()
}

func drawnAbout(a *App, w, h int) string {
	a.SetSize(w, h)
	a.refreshCacheIfNeeded()
	a.screen.BeginFrame(render.DefaultPalette().Bg)
	a.drawAboutModal(render.Rect{Y: 1, W: w, H: h - 2}, render.DefaultPalette())
	return screenPlainText(a.screen)
}

func TestAboutShowsWhatAnUpdateBringsOverTheWhatsNewList(t *testing.T) {
	u := newHub(t, 180, 50)
	log := buildinfo.Changelog()
	run := runningRelease(t, log[2].Version)
	st := buildinfo.VersionStatus{Running: run, Installed: buildinfo.Info{Version: log[0].Version}, ClientOutdated: true, CheckedAt: time.Now()}
	u.a.setVersionStatusCache(st, nil)
	u.a.ui.overlay = overlayAbout
	n := len(log[0].Details) + len(log[1].Details)
	want := fmt.Sprintf("You run %s. Updating gives you %s and %s: %d changes", log[2].Version, log[1].Version, log[0].Version, n)
	screen := drawnAbout(u.a, 180, 50+2*n) // any number of entries: the card takes 70% of the height
	at := -1
	for _, part := range []string{want, "Harnesses", "CHANGE", log[0].Version, "You are on " + log[2].Version} {
		i := strings.Index(screen[at+1:], part)
		if i < 0 {
			t.Fatalf("%q is missing, or not below the part before it:\n%s", part, screen)
		}
		at += i + 1
	}
	key := func(name string) { u.a.handleAboutModalKey(keymap.Key{Name: name}) }
	cursor := func() int { return u.a.aboutNotesFacts().Cursor.At }
	key("j")
	if cursor() != 1 {
		t.Fatalf("j: cursor at %d", cursor())
	}
	key("G")
	key("g")
	if cursor() != 0 {
		t.Fatalf("g: cursor at %d", cursor())
	}
	key("enter")
	if screen := drawnAbout(u.a, 180, 50); !strings.Contains(screen, "CHANGED") || !strings.Contains(screen, "enter or t updates Mabuchii") {
		t.Fatalf("enter opens the entry:\n%s", screen)
	}
	key("enter") // it is not in the running app yet: a question, and About is there again after it
	if u.a.ui.overlay != overlayPicker {
		t.Fatalf("the update is offered, got overlay %q", u.a.ui.overlay)
	}
	u.press("esc")
	if u.a.ui.overlay != overlayAbout {
		t.Fatalf("after the question: overlay %q", u.a.ui.overlay)
	}
	key("esc")
	if u.a.ui.overlay != overlayAbout {
		t.Fatal("the first esc closes the entry, not About")
	}
	key("esc")
	if u.a.ui.overlay != overlayNone {
		t.Fatal("esc closes About")
	}

	// A small window: the versions get shorter, the list stays.
	if small := drawnAbout(u.a, 80, 24); !strings.Contains(small, "CHANGE") || !strings.Contains(small, "Updating gives you") || strings.Contains(small, "Harnesses") {
		t.Fatalf("80x24:\n%s", small)
	}
	if tiny := drawnAbout(u.a, 80, 13); !strings.Contains(tiny, "Updating gives you") {
		t.Fatalf("80x13:\n%s", tiny)
	}
	u.set("setting", "ui.about_changelog", "value", false)
	if off := drawnAbout(u.a, 180, 50); strings.Contains(off, "STATE") || !strings.Contains(off, "RUNNING CLIENT") {
		t.Fatalf("without the list:\n%s", off)
	}
}

// Mabuchii can install a version before any daemon has made its records.
func TestAboutAsksTheInstalledProgramForItsChanges(t *testing.T) {
	u := newHub(t, 132, 40)
	run := runningRelease(t, "v9.0.0")
	dir := t.TempDir()
	log := filepath.Join(dir, "log.json")
	out, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	entries := []buildinfo.ChangelogEntry{{Version: "v9.0.1", Summary: "Nine", Details: []buildinfo.Change{{Text: "A [[New Thing]]", Look: "there"}, {Text: "Another"}}}}
	if err := buildinfo.WriteChangelog(out, entries); err != nil {
		t.Fatal(err)
	}
	out.Close()
	exe := filepath.Join(dir, "bright")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n[ \"$*\" = 'release changes --after v9.0.0' ] && cat '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := buildinfo.VersionStatus{Running: run, Installed: buildinfo.Info{Version: "v9.0.1"}, InstalledPath: exe, ClientOutdated: true, CheckedAt: time.Now()}
	if text := u.a.aboutUpdate(st); !strings.Contains(text, "reading what is new") {
		t.Fatalf("before the answer: %q", text)
	}
	u.a.readComing(st)
	if text := u.a.aboutUpdate(st); text != "You run v9.0.0. Updating gives you v9.0.1: 2 changes" {
		t.Fatalf("after the answer: %q", text)
	}
	if got := whatsnew.After(u.a.changeRecords("v9.0.1 New"), "v9.0.0", ""); got.Changes != 1 {
		t.Fatalf("a search narrows them too: %+v", got)
	}
	// Once the records are there, no change is listed twice.
	u.add("change", domain.ChangeID("v9.0.1", 0), map[string]any{"title": "A New Thing", "version": "v9.0.1"})
	u.a.refreshCacheIfNeeded()
	if got := whatsnew.After(u.a.changeRecords(""), "v9.0.0", ""); got.Changes != 1 {
		t.Fatalf("records and program both count: %+v", got)
	}
	st.InstalledPath = filepath.Join(dir, "missing")
	st.Installed.Version = "v9.0.2"
	u.a.readComing(st)
	if text := u.a.aboutUpdate(st); !strings.Contains(text, "v9.0.1") {
		t.Fatalf("what is known still shows: %q", text)
	}
}

func TestAboutDrawsDividerBetweenPendingUpdateAndLocalRunningBuild(t *testing.T) {
	u := newHub(t, 180, 50)
	for _, rec := range u.a.search.findRecords("change", "") {
		if _, err := u.st.SetProperty(t.Context(), rec.Ref(), "archived", true); err != nil {
			t.Fatal(err)
		}
	}
	u.add("change", "v9.0.5-1", map[string]any{"title": "Pending release change", "version": "v9.0.5", "state": domain.ChangeNew})
	u.add("change", "v9.0.2-1", map[string]any{"title": "Already available change", "version": "v9.0.2", "state": domain.ChangeNew})

	run := runningRelease(t, "v9.0.4-local")
	st := buildinfo.VersionStatus{
		Running:        run,
		Installed:      buildinfo.Info{Version: "v9.0.5"},
		ClientOutdated: true,
		CheckedAt:      time.Now(),
	}
	u.a.setVersionStatusCache(st, nil)
	u.a.ui.overlay = overlayAbout

	screen := drawnAbout(u.a, 180, 50)
	pendingIdx := strings.Index(screen, "Pending release change")
	dividerIdx := strings.Index(screen, "You are on v9.0.4-local")
	availIdx := strings.Index(screen, "Already available change")
	if pendingIdx < 0 || dividerIdx < 0 || availIdx < 0 || !(pendingIdx < dividerIdx && dividerIdx < availIdx) {
		t.Fatalf("expected divider between pending v9.0.5 and available v9.0.2 for local build v9.0.4-local:\n%s", screen)
	}
	if !strings.Contains(screen, "NEW IN v9.0.5 · pending update") || !strings.Contains(screen, "after update") {
		t.Fatalf("expected pending update badge and state on v9.0.5:\n%s", screen)
	}
	if !strings.Contains(screen, "Updating gives you v9.0.5: 1 change") {
		t.Fatalf("expected update summary banner for local build:\n%s", screen)
	}
}

func TestAboutListUsesMinorPageWhatsNewBindings(t *testing.T) {
	u := newHub(t, 180, 50)
	u.a.ui.overlay = overlayAbout
	drawnAbout(u.a, 180, 50)

	allSize := u.a.aboutNotesFacts().Cursor.Size
	u.a.handleAboutModalKey(keymap.Key{Name: "tab"})
	filteredSize := u.a.aboutNotesFacts().Cursor.Size
	if filteredSize >= allSize {
		t.Fatalf("tab filter in About did not narrow list: before=%d after=%d", allSize, filteredSize)
	}
	u.a.handleAboutModalKey(keymap.Key{Name: "tab"})
	if got := u.a.aboutNotesFacts().Cursor.Size; got != allSize {
		t.Fatalf("second tab did not restore list: got=%d want=%d", got, allSize)
	}
	u.a.handleAboutModalKey(keymap.Key{Name: "backtab"})
	if got := u.a.aboutNotesFacts().Cursor.Size; got != filteredSize {
		t.Fatalf("backtab filter in About did not narrow list: got=%d want=%d", got, filteredSize)
	}
	u.a.handleAboutModalKey(keymap.Key{Name: "]", Rune: ']'})
	if got := u.a.aboutNotesFacts().Cursor.Size; got != allSize {
		t.Fatalf("] view cycle in About did not restore list: got=%d want=%d", got, allSize)
	}

	// Built-in migrated bindings stay active even when ui.page_minor_modes is off.
	u.set("setting", "ui.page_minor_modes", "value", false)
	u.a.reloadCache()
	u.a.handleAboutModalKey(keymap.Key{Name: "enter"})
	if u.a.aboutNotesFacts().Extra["drawer"] != "open" {
		t.Fatal("enter did not open entry in About with ui.page_minor_modes=false")
	}
	u.a.handleAboutModalKey(keymap.Key{Name: "esc"})

	// Explicitly disabling bind.whatsnew.open suppresses enter in About as well,
	// and disabling bind.trait.tabs.next suppresses tab in About.
	u.set("setting", "ui.page_minor_modes", "value", true)
	u.set("binding", "bind.whatsnew.open", "enabled", false)
	u.set("binding", "bind.trait.tabs.next", "enabled", false)
	u.a.reloadCache()
	u.a.handleAboutModalKey(keymap.Key{Name: "enter"})
	if u.a.aboutNotesFacts().Extra["drawer"] == "open" {
		t.Fatal("disabled bind.whatsnew.open still opened entry in About")
	}
	u.a.handleAboutModalKey(keymap.Key{Name: "tab"})
	if got := u.a.aboutNotesFacts().Cursor.Size; got != allSize {
		t.Fatalf("disabled bind.trait.tabs.next still narrowed list in About: got=%d want=%d", got, allSize)
	}
}

func TestAboutShowsStoreSizeWithOptOut(t *testing.T) {
	u := newHub(t, 180, 50)
	u.a.ui.overlay = overlayAbout
	u.a.about.setDiskStats(store.DiskStats{
		DBBytes:       2 * 1024 * 1024 * 1024,
		WALBytes:      4 * 1024 * 1024,
		PageSize:      4096,
		PageCount:     524288,
		FreelistCount: 458752,
		AutoVacuum:    0,
		Measured:      true,
	})

	// Compact About (with What's New list) shows store size inline on the Store line.
	compact := drawnAbout(u.a, 180, 50)
	if !strings.Contains(compact, "2.00 GB") || !strings.Contains(compact, "auto_vacuum off") {
		t.Fatalf("compact About missing store size:\n%s", compact)
	}

	// Expanded About (without What's New list) shows dedicated Store Size row.
	u.set("setting", "ui.about_changelog", "value", false)
	expanded := drawnAbout(u.a, 180, 50)
	if !strings.Contains(expanded, "Store Size") || !strings.Contains(expanded, "2.00 GB") {
		t.Fatalf("expanded About missing Store Size row:\n%s", expanded)
	}

	// Opt-out setting hides store size.
	u.set("setting", aboutStoreSizeSetting, "value", false)
	hidden := drawnAbout(u.a, 180, 50)
	if strings.Contains(hidden, "Store Size") || strings.Contains(hidden, "2.00 GB") {
		t.Fatalf("About still showed store size with ui.about_store_size=false:\n%s", hidden)
	}
}
