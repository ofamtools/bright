package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

func TestFocusableBrandOpensAboutAndCompactToggleFoldsNav(t *testing.T) {
	u := newSideTabsUI(t, 160, 40)
	u.screen()

	// Focus Mabuchii brand badge -> Enter opens About (which includes What's New).
	u.press("g", "\\", "g", "g")
	u.screen()
	if got := u.a.sideTabs.Row(); got != brandTarget {
		t.Fatalf("g g landed on %q, want %q", got, brandTarget)
	}
	u.press("enter")
	if u.a.ui.currentOverlay() != overlayAbout {
		t.Fatalf("enter on brand badge opened overlay=%v, want overlayAbout", u.a.ui.currentOverlay())
	}
	u.press("esc")

	// Focus compact/fold toggle -> Enter collapses to compact width, Enter again expands.
	u.press("g", "\\", "g", "g", "j")
	u.screen()
	if got := u.a.sideTabs.Row(); got != foldTarget {
		t.Fatalf("j from brand landed on %q, want %q", got, foldTarget)
	}
	u.press("enter")
	u.screen()
	u.wantWidth(foldedTabs)

	// Still focusable in compact mode to expand back.
	u.press("enter")
	u.screen()
	if w := u.a.sideTabsWidth(160); w <= foldedTabs {
		t.Fatalf("second enter on fold toggle kept compact width=%d", w)
	}
}

// The queue and the pipelines that the alert is about here. It knows them only from the data.
const (
	releaseQueueID  = "goes-out"
	releasePipeline = "make-it"
	updatePipeline  = "swap-it"
)

// addReleaseQueue has the settings name a queue and an update of its own.
func (u *pageTabsUI) addReleaseQueue(props map[string]any) {
	props["runPipelineId"] = releasePipeline
	u.set("setting", domain.ReleaseQueueSetting, "value", releaseQueueID)
	u.set("setting", domain.UpdatePipelineSetting, "value", updatePipeline)
	u.add("queue", releaseQueueID, props)
}

func TestReleaseBlockerShowsRedGradientAndFixPickerResolvesIt(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.addReleaseQueue(map[string]any{
		"title":       "Everything goes out",
		"held":        true,
		"blockReason": "Protected local build v0.3.256-local from being overwritten by v0.3.257",
	})
	u.a.refreshCacheIfNeeded()

	b, blocked := u.a.releaseBlocker()
	if !blocked || b.kind != "local_build" {
		t.Fatalf("expected local_build release blocker, got blocked=%v %+v", blocked, b)
	}

	scr := u.screen()
	if !strings.Contains(scr, "RELEASE BLOCKED") {
		t.Fatalf("top bar missing RELEASE BLOCKED badge:\n%s", scr)
	}
	if !strings.Contains(scr, "Fix Release") {
		t.Fatalf("left nav missing Fix Release alert pill:\n%s", scr)
	}

	// Brand bar must use a pure red gradient (multiple red-dominant shades, never rainbow green/blue).
	r := u.a.brand.place()
	cells := u.cells(r)
	if n := backgrounds(cells); n < 3 {
		t.Fatalf("expected red gradient across brand bar, got only %d unique bg color(s)", n)
	}
	for i, c := range cells {
		cr, cg, cb := c.BG.Components()
		if cr <= cg || cr <= cb {
			t.Fatalf("brand cell %d has non-red background RGB(%d,%d,%d) — must be red gradient, not rainbow", i, cr, cg, cb)
		}
	}

	// Clicking the top RELEASE BLOCKED badge opens the interactive Fix Release picker.
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "release_blocker", -1))
	pickerScr := u.screen()
	if u.a.ui.currentOverlay() != overlayPicker || !strings.Contains(pickerScr, "Release Blocked") || !strings.Contains(pickerScr, "Fix & resume release queue") {
		t.Fatalf("clicking release_blocker badge did not open fix picker: overlay=%v\n%s", u.a.ui.currentOverlay(), pickerScr)
	}

	// Applying unhold_start clears blockReason and unholds the queue.
	u.a.applyReleaseBlockerFix(b, "unhold_start")
	u.a.refreshCacheIfNeeded()
	if _, stillBlocked := u.a.releaseBlocker(); stillBlocked {
		t.Fatal("release blocker should be cleared after unhold_start fix")
	}
}

func TestReleaseBlockerIgnoresTransientDaemonOpeningAndFlagsRealErrors(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)

	// Routine daemon startup opening SQLite is transient and must not raise RELEASE BLOCKED.
	u.a.setVersionStatusCache(buildinfo.VersionStatus{
		DaemonRunning: true,
		DaemonWaiting: true,
		DataNotReady:  "The daemon runs and all panes live on. It opens its data now: /tmp/bright.db",
	}, nil)
	if b, blocked := u.a.releaseBlocker(); blocked {
		t.Fatalf("transient daemon DB opening should not be a release blocker, got %+v", b)
	}

	// A continuous failure becomes visible after the default grace period.
	start := time.Now()
	u.a.frame.begin(start)
	defer u.a.frame.end()
	u.a.setVersionStatusCache(buildinfo.VersionStatus{
		DaemonRunning: true,
		DaemonWaiting: true,
		DataNotReady:  "The daemon runs and all panes live on, but it can not open its data and tries again every second: permission denied (/tmp/bright.db)",
	}, nil)
	if b, blocked := u.a.releaseBlocker(); blocked {
		t.Fatalf("first daemon error: %+v", b)
	}
	u.a.frame.begin(start.Add(14 * time.Second))
	if b, blocked := u.a.releaseBlocker(); blocked {
		t.Fatalf("daemon error during grace: %+v", b)
	}
	u.a.frame.begin(start.Add(16 * time.Second))
	if b, blocked := u.a.releaseBlocker(); !blocked || b.kind != "daemon" {
		t.Fatalf("expected daemon blocker on DB open failure, got blocked=%v %+v", blocked, b)
	}

	// A clean probe resets the timer. A new failure gets its own configured grace.
	u.a.setVersionStatusCache(buildinfo.VersionStatus{DaemonRunning: true}, nil)
	if b, blocked := u.a.releaseBlocker(); blocked {
		t.Fatalf("healthy daemon still blocked: %+v", b)
	}
	u.set("setting", releaseBlockerGraceSetting, "value", 2)
	u.a.refreshCacheIfNeeded()
	u.a.setVersionStatusCache(buildinfo.VersionStatus{
		DaemonRunning: true,
		NotUpgraded:   "The daemon stays on v0.3.5 and all panes live on: exec format error",
	}, nil)
	if b, blocked := u.a.releaseBlocker(); blocked {
		t.Fatalf("new daemon error inherited the previous timer: %+v", b)
	}
	u.a.frame.begin(start.Add(19 * time.Second))
	if b, blocked := u.a.releaseBlocker(); !blocked || b.kind != "daemon" {
		t.Fatalf("expected daemon blocker on NotUpgraded, got blocked=%v %+v", blocked, b)
	}

}

func TestReleaseBlockerDuringUpgrade(t *testing.T) {
	for _, tc := range []struct {
		pipeline, status string
		version          buildinfo.VersionStatus
	}{
		{releasePipeline, "running", buildinfo.VersionStatus{NotUpgraded: "restarting"}},
		{updatePipeline, "queued", buildinfo.VersionStatus{DataNotReady: "reconnecting"}},
	} {
		t.Run(tc.pipeline, func(t *testing.T) {
			u := newSideTabsUI(t, 180, 40)
			u.addReleaseQueue(map[string]any{"title": "Everything goes out"})
			u.add("run", "upgrade", map[string]any{"pipelineId": tc.pipeline, "status": "passed"})
			u.a.refreshCacheIfNeeded()
			u.a.setVersionStatusCache(tc.version, nil)
			// The daemon error predates the run so debounce alone cannot mask it.
			u.a.frame.begin(time.Now().Add(-2 * time.Minute))
			defer u.a.frame.end()
			u.a.releaseBlocker()
			u.a.frame.begin(time.Now())
			if b, blocked := u.a.releaseBlocker(); blocked {
				t.Fatalf("just finished upgrade: %+v", b)
			}
			u.a.frame.begin(time.Now().Add(time.Minute))
			if b, blocked := u.a.releaseBlocker(); !blocked || b.kind != "daemon" {
				t.Fatalf("persistent error after upgrade: %+v", b)
			}
			u.set("run", "upgrade", "status", tc.status)
			u.a.refreshCacheIfNeeded()
			u.a.frame.begin(time.Now().Add(2 * time.Minute))
			if b, blocked := u.a.releaseBlocker(); blocked {
				t.Fatalf("active upgrade: %+v", b)
			}
		})
	}
}

func TestReleaseBlockerImmediateDuringDaemonGrace(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.a.setVersionStatusCache(buildinfo.VersionStatus{NotUpgraded: "restarting"}, nil)
	u.addReleaseQueue(map[string]any{"title": "Everything goes out"})
	u.add("run", "release", map[string]any{"pipelineId": releasePipeline, "status": "failed"})
	want := func(kind string) {
		t.Helper()
		u.a.refreshCacheIfNeeded()
		if b, blocked := u.a.releaseBlocker(); !blocked || b.kind != kind || (kind == "waiting_entry" && b.waiting != 1) {
			t.Fatalf("want immediate %s, got %+v", kind, b)
		}
	}
	want("failed_run")
	u.add("queue_entry", "entry-waits-1", map[string]any{"queueId": releaseQueueID, "state": "waits_for_you", "title": "Waiting branch"})
	want("waiting_entry")
	u.set("queue", releaseQueueID, "held", true)
	want("held")
}

func TestReleaseBlockerTimerCachesBetweenChecks(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.addReleaseQueue(map[string]any{"title": "Everything goes out", "held": true})
	u.a.refreshCacheIfNeeded()

	t0 := time.Now()
	u.a.frame.begin(t0)
	defer u.a.frame.end()

	if changed := u.a.tickReleaseBlocker(t0); !changed {
		t.Fatal("initial tickReleaseBlocker should report changed=true")
	}
	if b, blocked := u.a.releaseBlocker(); !blocked || b.kind != "held" {
		t.Fatalf("cached blocker = (%v, %+v), want held", blocked, b)
	}
	// Within the 5s interval, tickReleaseBlocker is a no-op and releaseBlocker returns cached state.
	if changed := u.a.tickReleaseBlocker(t0.Add(2 * time.Second)); changed {
		t.Fatal("tickReleaseBlocker inside interval should not fire")
	}
	// After the interval elapses, tickReleaseBlocker refreshes cleanly.
	if changed := u.a.tickReleaseBlocker(t0.Add(6 * time.Second)); changed {
		t.Fatal("unchanged blocker state after interval should report changed=false")
	}
}

// A failed release run blocks until another release of the same repo goes out after it.
func TestReleaseBlockerForgetsFailedRunOnceALaterReleaseIsOut(t *testing.T) {
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339Nano) }
	for name, c := range map[string]struct {
		pipeline string
		release  map[string]any
		blocked  bool
	}{
		"no release":            {releasePipeline, nil, true},
		"later release":         {releasePipeline, map[string]any{"repoId": "repo-a", "releasedAt": at(time.Hour)}, false},
		"earlier release":       {releasePipeline, map[string]any{"repoId": "repo-a", "releasedAt": at(-time.Hour)}, true},
		"another repo":          {releasePipeline, map[string]any{"repoId": "repo-b", "releasedAt": at(time.Hour)}, true},
		"its own release":       {releasePipeline, map[string]any{"repoId": "repo-a", "releasedAt": at(time.Hour), "runId": "run-x"}, true},
		"update of the program": {updatePipeline, map[string]any{"repoId": "repo-a", "releasedAt": at(time.Hour)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			u := newSideTabsUI(t, 180, 40)
			u.addReleaseQueue(map[string]any{"title": "Everything goes out", "repoId": "repo-a"})
			u.add("run", "run-x", map[string]any{"title": "Release", "pipelineId": c.pipeline, "status": "failed"})
			if c.release != nil {
				c.release["state"] = domain.ReleaseOut
				u.add("release", "release-x", c.release)
			}
			u.a.refreshCacheIfNeeded()
			if b, blocked := u.a.releaseBlocker(); blocked != c.blocked {
				t.Fatalf("blocked=%v, want %v: %+v", blocked, c.blocked, b)
			}
		})
	}
}
