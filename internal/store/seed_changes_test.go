package store

import (
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

func TestChangesComeFromTheChangelogOnceAndOnlyTheLastOnesAreNew(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(t.Context(), st); err != nil { // nouns and settings, and the real entries
		t.Fatal(err)
	}
	entry := func(version string, changes ...buildinfo.Change) buildinfo.ChangelogEntry {
		return buildinfo.ChangelogEntry{Version: version, Date: "2026-12-25", Summary: "About " + version, Details: changes}
	}
	log := []buildinfo.ChangelogEntry{
		entry("v9.0.4", buildinfo.Change{Text: "Four with [[Key Term]]; `ui.whatsnew_strip` turns it off", Open: "tasks", Steps: []buildinfo.Step{{Key: "enter", Does: "opens it"}, {Does: "type a name"}}}),
		entry("v9.0.3", buildinfo.Change{Text: "Three"}, buildinfo.Change{Text: "Three again"}),
		entry("v9.0.2", buildinfo.Change{Text: "Two"}),
		entry("v9.0.1", buildinfo.Change{Text: "One"}),
	}
	get := func(id string) domain.Record {
		t.Helper()
		rec, err := st.Get(t.Context(), domain.Ref{Kind: "change", ID: id})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return rec
	}
	if err := seedChangesFrom(t.Context(), st, log); err != nil {
		t.Fatal(err)
	}
	four := get("v9.0.4-1")
	if four.StringProp("state") != domain.ChangeNew || four.Title() != "Four with Key Term; ui.whatsnew_strip turns it off" ||
		four.StringProp("steps") != "enter => opens it\ntype a name" || four.StringProp("setting") != domain.WhatsNewStripSetting ||
		four.StringProp("feature") != "Key Term" || four.StringProp("release") != "About v9.0.4" {
		t.Fatalf("the newest entry: %#v", four.Props)
	}
	if get("v9.0.3-2").StringProp("state") != domain.ChangeNew || get("v9.0.2-1").StringProp("state") != domain.ChangeNew || get("v9.0.1-1").StringProp("state") != domain.ChangeSeen {
		t.Fatal("the last three versions start as new, older ones as seen")
	}

	// A later start changes nothing; a newer version adds only its own entries.
	if _, err := st.SetProperty(t.Context(), four.Ref(), "state", domain.ChangeWorks); err != nil {
		t.Fatal(err)
	}
	log = append([]buildinfo.ChangelogEntry{entry("v9.0.5", buildinfo.Change{Text: "Five"})}, log...)
	for range 2 {
		if err := seedChangesFrom(t.Context(), st, log); err != nil {
			t.Fatal(err)
		}
	}
	if get("v9.0.5-1").StringProp("state") != domain.ChangeNew || get("v9.0.4-1").StringProp("state") != domain.ChangeWorks || get("v9.0.1-1").StringProp("state") != domain.ChangeSeen {
		t.Fatal("a new version is new; what the owner marked stays")
	}
}
