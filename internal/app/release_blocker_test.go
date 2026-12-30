package app

import (
	"strings"
	"testing"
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

func TestReleaseBlockerShowsRedGradientAndFixPickerResolvesIt(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.add("queue", releaseQueueID, map[string]any{
		"title":       "Release Mabuchii",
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
