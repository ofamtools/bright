package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// After g U updates the window binary while the daemon is still on an older version,
// What's new must immediately display the running binary's own entries from its embedded changelog.
func TestWhatsNewShowsRunningBinaryChangesBeforeDaemonUpdates(t *testing.T) {
	log := buildinfo.Changelog()
	if len(log) < 2 || len(log[0].Details) == 0 {
		t.Skip("changelog needs at least two releases")
	}
	newest, older := log[0], log[1]
	u := newHub(t, 140, 42)
	ctx := t.Context()

	// Simulate a DB last updated by the older daemon: no change records for newest, data_version = older.
	for i := range newest.Details {
		_ = u.st.Delete(ctx, domain.Ref{Kind: "change", ID: domain.ChangeID(newest.Version, i)})
	}
	if _, err := u.st.Upsert(ctx, "data_version", "mabuchii", map[string]any{"title": "Saved data", "version": older.Version}); err != nil {
		t.Fatal(err)
	}

	prev := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = prev })
	buildinfo.Version = newest.Version
	u.a.refreshCacheIfNeeded()

	if err := u.a.runAction("ui.page.whatsnew", nil); err != nil {
		t.Fatal(err)
	}
	screen := u.screen()
	if !strings.Contains(screen, newest.Version) || !strings.Contains(screen, "you are here") {
		t.Fatalf("What's new missing running version %s before daemon update:\n%s", newest.Version, screen)
	}
	if !strings.Contains(screen, "daemon on "+older.Version) {
		t.Fatalf("What's new should note daemon lag (%s):\n%s", older.Version, screen)
	}

	// Opening the release page for the running binary's version works before daemon updates.
	if err := u.a.runAction("ui.page.release", map[string]any{"version": newest.Version}); err != nil {
		t.Fatalf("open release %s before daemon update: %v", newest.Version, err)
	}

	// "Take me there" works for an unsaved running-binary entry with an open target.
	for i, c := range newest.Details {
		if c.Open != "" {
			if err := u.a.runAction("ui.change.try", map[string]any{"id": domain.ChangeID(newest.Version, i)}); err != nil {
				t.Fatalf("ui.change.try on unsaved %s: %v", domain.ChangeID(newest.Version, i), err)
			}
			break
		}
	}

	// Marking an unsaved running-binary entry explains that the daemon has not moved data on yet.
	if err := u.a.runAction("change.mark", map[string]any{"id": domain.ChangeID(newest.Version, 0), "state": domain.ChangeWorks}); err == nil || !strings.Contains(err.Error(), older.Version) {
		t.Fatalf("expected daemon-lag explanation on change.mark, got %v", err)
	}

	// Once the daemon catches up and seeds newest, no duplicate entries appear.
	if err := u.st.MoveOn(ctx); err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	count := 0
	for _, rec := range u.a.changeRecords("") {
		if rec.StringProp("version") == newest.Version {
			count++
		}
	}
	if count != len(newest.Details) {
		t.Fatalf("got %d records for %s after MoveOn, want %d", count, newest.Version, len(newest.Details))
	}
}
