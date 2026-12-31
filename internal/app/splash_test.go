package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/splash"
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
	// Top rows must not contain Christmas string-light garland bulbs.
	for y := 0; y < 3; y++ {
		for x := range 100 {
			if u.a.screen.CellAt(x, y).Rune == '●' {
				t.Fatalf("unexpected garland bulb at (%d,%d):\n%s", x, y, out.String())
			}
		}
	}

	// Custom image slot is reserved when useImage=true under ui.splash_style=auto.
	slot, ok := u.a.drawSplash(100, 28, u.a.ui.currentPalette(), now, true)
	if !ok || slot.W == 0 || slot.H == 0 {
		t.Fatalf("expected custom splash image slot in auto mode, got ok=%v slot=%+v", ok, slot)
	}

	// Ticking hydrates caches step-by-step from 0% to 100% and NEVER auto-dismisses.
	if _, prog0, _ := u.a.splash.snapshot(now); prog0 != 0 {
		t.Fatalf("initial splash hydration progress = %v, want 0", prog0)
	}
	for i := 1; i <= 10 && !u.a.splash.hydrated(); i++ {
		if !u.a.tickSplash(now.Add(time.Duration(i*50) * time.Millisecond)) {
			t.Fatalf("tick %d should report work while hydrating", i)
		}
	}
	if !u.a.splash.hydrated() {
		t.Fatal("splash hydration should complete across ticks")
	}
	if _, progDone, status := u.a.splash.snapshot(now); progDone != 1 || !strings.Contains(status, "ready") {
		t.Fatalf("after hydration: progress=%v status=%q, want 1 and ready", progDone, status)
	}
	if !u.a.splashActive(now.Add(10 * time.Minute)) {
		t.Fatal("splash must stay active after hydration until the user types or clicks")
	}

	// Mouse release/wheel alone must not dismiss; keypress or click dismisses immediately.
	u.a.dismissSplash(keymap.Key{Mouse: keymap.MouseEvent{Kind: keymap.MouseRelease, X: 10, Y: 10}})
	if !u.a.splashActive(now) {
		t.Fatal("mouse release should not dismiss splash")
	}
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

func TestSplashClockIndependentOfHydration(t *testing.T) {
	start := time.Unix(0, 0)
	s := newSplashState(false)
	s.start(start, make([]splashHydrateStep, 2))
	later := start.Add(5 * splash.FrameInterval)
	if frame, progress, _ := s.snapshot(later); frame != 5 || progress != 0 {
		t.Fatalf("before hydration got frame %d and progress %v", frame, progress)
	}
	s.tick(later)
	s.tick(later)
	if frame, progress, _ := s.snapshot(later); frame != 5 || progress != 1 {
		t.Fatalf("after hydration got frame %d and progress %v", frame, progress)
	}
	if s.tick(later) || !s.tick(later.Add(splash.FrameInterval)) {
		t.Fatal("ready splash should request redraws on animation boundaries")
	}
}
