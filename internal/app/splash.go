package app

import (
	"os"
	"time"

	"ofam.dev/mabuchii/internal/brandicon"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/splash"
	"ofam.dev/mabuchii/internal/render"
)

const (
	splashEnabledSetting  = "ui.splash"
	splashDurationSetting = "ui.splash_duration_ms"
	splashStyleSetting    = "ui.splash_style"
	defaultSplashDuration = 1800 * time.Millisecond
)

// splashState tracks the startup animated lantern splash screen.
type splashState struct {
	active    bool
	skipOnRun bool
	startedAt time.Time
	duration  time.Duration
	frame     int
}

func newSplashState(skipOnRun bool) *splashState { return &splashState{skipOnRun: skipOnRun} }

func (s *splashState) start(now time.Time, dur time.Duration) {
	if s == nil || s.skipOnRun {
		return
	}
	s.active = true
	s.startedAt = now
	s.duration = dur
	s.frame = 0
}

func (s *splashState) isActive(now time.Time) bool {
	if s == nil || !s.active {
		return false
	}
	elapsed := now.Sub(s.startedAt)
	if elapsed >= s.duration {
		s.active = false
		return false
	}
	if elapsed > 0 {
		s.frame = int(elapsed / splash.FrameInterval)
	}
	return true
}

func (s *splashState) tick(now time.Time) bool {
	if s == nil || !s.active {
		return false
	}
	elapsed := now.Sub(s.startedAt)
	if elapsed >= s.duration {
		s.active = false
		return true
	}
	nextFrame := int(elapsed / splash.FrameInterval)
	if nextFrame != s.frame {
		s.frame = nextFrame
		return true
	}
	return false
}

func (s *splashState) dismiss(k keymap.Key) bool {
	if s == nil || !s.active {
		return false
	}
	if k.IsMouse() {
		if k.Mouse.Kind == keymap.MouseRelease {
			return true
		}
		s.active = false
		return true
	}
	if k.Name == "" && k.Rune == 0 {
		return false
	}
	s.active = false
	return true
}

func (s *splashState) snapshot(now time.Time) (frame int, progress float64) {
	if s == nil {
		return 0, 1
	}
	dur := max(s.duration, time.Millisecond)
	return s.frame, float64(now.Sub(s.startedAt)) / float64(dur)
}

// startSplash activates the startup lantern splash for interactive TUI sessions when
// ui.splash is enabled. Headless tests that call New/RenderFrame never trigger Run, so
// they remain unaffected unless they opt in explicitly.
func (a *App) startSplash(now time.Time) {
	if !a.ui.settingBool(splashEnabledSetting, true) {
		return
	}
	ms := a.ui.settingInt(splashDurationSetting, int(defaultSplashDuration/time.Millisecond))
	if ms < 200 {
		ms = 200
	} else if ms > 10000 {
		ms = 10000
	}
	a.splash.start(now, time.Duration(ms)*time.Millisecond)
}

func (a *App) splashStyle() splash.Style {
	return splash.ParseStyle(a.ui.settingValue(splashStyleSetting, string(splash.StyleAuto)))
}

func (a *App) splashUsesImage() bool {
	if a.splashStyle() != splash.StyleAuto {
		return false
	}
	return brandicon.Wanted(a.ui.settingValue("ui.brand_icon", "auto"), os.Getenv)
}

func (a *App) splashActive(now time.Time) bool { return a.splash.isActive(now) }
func (a *App) tickSplash(now time.Time) bool   { return a.splash.tick(now) }
func (a *App) dismissSplash(k keymap.Key) bool { return a.splash.dismiss(k) }
func (a *App) drawSplash(sw, sh int, pal render.Palette, now time.Time, useImage bool) (render.Rect, bool) {
	frame, progress := a.splash.snapshot(now)
	return splash.DrawWith(a.screen, render.Rect{W: sw, H: sh}, pal, frame, progress, splash.Options{
		Style:    a.splashStyle(),
		UseImage: useImage,
	})
}
