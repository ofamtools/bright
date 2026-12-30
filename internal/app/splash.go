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
	splashEnabledSetting = "ui.splash"
	splashStyleSetting   = "ui.splash_style"
)

// splashState tracks the startup animated lantern splash screen. It remains visible
// until dismissed by a keypress or mouse click.
type splashState struct {
	active    bool
	skipOnRun bool
	startedAt time.Time
	frame     int
}

func newSplashState(skipOnRun bool) *splashState { return &splashState{skipOnRun: skipOnRun} }

func (s *splashState) start(now time.Time) {
	if s == nil || s.skipOnRun {
		return
	}
	s.active = true
	s.startedAt = now
	s.frame = 0
}

func (s *splashState) isActive(now time.Time) bool {
	if s == nil || !s.active {
		return false
	}
	if elapsed := now.Sub(s.startedAt); elapsed > 0 {
		s.frame = int(elapsed / splash.FrameInterval)
	}
	return true
}

func (s *splashState) tick(now time.Time) bool {
	if s == nil || !s.active {
		return false
	}
	elapsed := now.Sub(s.startedAt)
	nextFrame := 0
	if elapsed > 0 {
		nextFrame = int(elapsed / splash.FrameInterval)
	}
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
		if k.Mouse.Kind == keymap.MousePress {
			s.active = false
			return true
		}
		return true
	}
	if k.Name == "" && k.Rune == 0 {
		return false
	}
	s.active = false
	return true
}

func (s *splashState) snapshot() int {
	if s == nil {
		return 0
	}
	return s.frame
}

// startSplash activates the startup lantern splash for interactive TUI sessions when
// ui.splash is enabled. Headless tests that call New/RenderFrame never trigger Run, so
// they remain unaffected unless they opt in explicitly.
func (a *App) startSplash(now time.Time) {
	if !a.ui.settingBool(splashEnabledSetting, true) {
		return
	}
	a.splash.start(now)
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
func (a *App) drawSplash(sw, sh int, pal render.Palette, _ time.Time, useImage bool) (render.Rect, bool) {
	frame := a.splash.snapshot()
	return splash.DrawWith(a.screen, render.Rect{W: sw, H: sh}, pal, frame, 0, splash.Options{
		Style:    a.splashStyle(),
		UseImage: useImage,
	})
}
