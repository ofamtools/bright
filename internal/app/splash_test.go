package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
)

func TestStartupSplashLifecycleAndDismiss(t *testing.T) {
	u := newSideTabsUI(t, 100, 28)

	// Headless New() must never activate the splash automatically.
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if u.a.splashActive(now) {
		t.Fatal("headless New() must not start splash automatically")
	}

	// Interactive startup activates splash when ui.splash is true.
	u.a.startSplash(now)
	if !u.a.splashActive(now) {
		t.Fatal("startSplash should activate splash when ui.splash is enabled")
	}
	u.a.drawSplash(100, 28, u.a.ui.currentPalette(), now, false)
	var out strings.Builder
	for y := range 28 {
		for x := range 100 {
			r := u.a.screen.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			out.WriteRune(r)
		}
		out.WriteByte('\n')
	}
	if !strings.Contains(out.String(), "m a b u c h i i") {
		t.Fatalf("splash screen missing brand title:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "●") {
		t.Fatalf("splash screen missing festive garland bulbs:\n%s", out.String())
	}

	// Custom image slot is reserved when useImage=true under ui.splash_style=auto.
	slot, ok := u.a.drawSplash(100, 28, u.a.ui.currentPalette(), now, true)
	if !ok || slot.W == 0 || slot.H == 0 {
		t.Fatalf("expected custom splash image slot in auto mode, got ok=%v slot=%+v", ok, slot)
	}

	// Advancing a frame triggers redraw; exceeding ui.splash_duration_ms auto-dismisses.
	if !u.a.tickSplash(now.Add(200 * time.Millisecond)) {
		t.Fatal("tickSplash should advance animation frame")
	}
	if !u.a.tickSplash(now.Add(2 * time.Second)) {
		t.Fatal("tickSplash should trigger redraw when auto-dismissing")
	}
	if u.a.splashActive(now.Add(2 * time.Second)) {
		t.Fatal("splash must auto-dismiss after ui.splash_duration_ms")
	}

	// Any keypress or mouse click dismisses splash immediately.
	u.a.startSplash(now)
	if !u.a.dismissSplash(keymap.Key{Name: "j", Rune: 'j'}) {
		t.Fatal("keypress should dismiss active splash")
	}
	if u.a.splashActive(now) {
		t.Fatal("splash should be inactive after keypress dismiss")
	}

	u.a.startSplash(now)
	if !u.a.dismissSplash(keymap.MouseClick(10, 10)) {
		t.Fatal("mouse click should dismiss active splash")
	}
	if u.a.splashActive(now) {
		t.Fatal("splash should be inactive after mouse click dismiss")
	}

	// Opt-out via ui.splash=false prevents activation.
	u.set("setting", splashEnabledSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.a.startSplash(now)
	if u.a.splashActive(now) {
		t.Fatal("splash must stay disabled when ui.splash is false")
	}
}
