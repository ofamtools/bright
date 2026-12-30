package app

import (
	"os"
	"time"

	"ofam.dev/mabuchii/internal/brandicon"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/splash"
	"ofam.dev/mabuchii/internal/render"
)

const (
	splashEnabledSetting = "ui.splash"
	splashStyleSetting   = "ui.splash_style"
)

type splashHydrateStep struct {
	label string
	run   func()
}

// splashState tracks the startup animated lantern splash screen and its incremental
// cache hydration progress. It stays visible until dismissed by a keypress or click.
type splashState struct {
	active    bool
	skipOnRun bool
	startedAt time.Time
	frame     int
	steps     []splashHydrateStep
	stepIdx   int
}

func newSplashState(skipOnRun bool) *splashState { return &splashState{skipOnRun: skipOnRun} }

func (s *splashState) start(now time.Time, steps []splashHydrateStep) {
	if s == nil || s.skipOnRun {
		return
	}
	s.active = true
	s.startedAt = now
	s.frame = 0
	s.steps = steps
	s.stepIdx = 0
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

func (s *splashState) stepHydration() bool {
	if s == nil || !s.active || s.stepIdx >= len(s.steps) {
		return false
	}
	step := s.steps[s.stepIdx]
	s.stepIdx++
	if step.run != nil {
		step.run()
	}
	return true
}

func (s *splashState) tick(now time.Time) bool {
	if s == nil || !s.active {
		return false
	}
	hydrated := s.stepHydration()
	elapsed := now.Sub(s.startedAt)
	nextFrame := 0
	if elapsed > 0 {
		nextFrame = int(elapsed / splash.FrameInterval)
	}
	frameChanged := nextFrame != s.frame
	if frameChanged {
		s.frame = nextFrame
	}
	return hydrated || frameChanged
}

func (s *splashState) dismiss(k keymap.Key) bool {
	if s == nil || !s.active {
		return false
	}
	if k.IsMouse() {
		if k.Mouse.Kind == keymap.MousePress {
			s.active = false
			s.steps = nil
			return true
		}
		return true
	}
	if k.Name == "" && k.Rune == 0 {
		return false
	}
	s.active = false
	s.steps = nil
	return true
}

func (s *splashState) snapshot() (frame int, progress float64, status string) {
	if s == nil {
		return 0, 1, ""
	}
	total := len(s.steps)
	if total == 0 || s.stepIdx >= total {
		return s.frame, 1, "ready · press any key or click to continue"
	}
	return s.frame, float64(s.stepIdx) / float64(total), s.steps[s.stepIdx].label + " · any key to skip"
}

func (s *splashState) hydrated() bool {
	return s == nil || s.stepIdx >= len(s.steps)
}

// startSplash activates the startup lantern splash for interactive TUI sessions when
// ui.splash is enabled, queueing frequently used page and lookup caches to hydrate
// incrementally while the progress bar fills.
func (a *App) startSplash(now time.Time) {
	if !a.ui.settingBool(splashEnabledSetting, true) {
		return
	}
	a.splash.start(now, a.buildHydrationSteps())
}

// buildHydrationSteps returns the ordered list of frequently used caches warmed during
// the startup splash so first navigation to core pages is instant.
func (a *App) buildHydrationSteps() []splashHydrateStep {
	warmPage := func(id pageID) func() {
		return func() {
			p, ok := a.hosted.page(id)
			if !ok {
				return
			}
			snap := newPageSnapshot(a)
			sw, sh := a.screen.Size()
			if sw > 0 && sh > 2 {
				p.Do(page.Settle{W: sw, H: sh - 2}, snap)
			}
			_ = p.Facts(snap)
		}
	}
	return []splashHydrateStep{
		{
			label: "hydrating pane & unread caches…",
			run: func() {
				a.refreshCacheIfNeeded()
				a.mail.loadPaneMessages()
				if a.mux != nil {
					for _, p := range a.mux.List() {
						_ = a.lib.paneLatestTurn(p.ID)
						_ = a.paneUnreadTurns(p.ID)
						break
					}
				}
			},
		},
		{
			label: "hydrating focus workspace…",
			run:   warmPage(pageFocus),
		},
		{
			label: "hydrating task hub & tree…",
			run:   warmPage(pageTasks),
		},
		{
			label: "hydrating panes & sidebar…",
			run: func() {
				warmPage(pageByPane)()
				_ = a.activeSideNav()
			},
		},
		{
			label: "hydrating feed & timeline…",
			run:   warmPage(pageFeed),
		},
		{
			label: "hydrating what's new & decisions…",
			run: func() {
				warmPage(pageWhatsNew)()
				warmPage(pageQuestions)()
			},
		},
	}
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
	frame, progress, status := a.splash.snapshot()
	return splash.DrawWith(a.screen, render.Rect{W: sw, H: sh}, pal, frame, progress, splash.Options{
		Style:    a.splashStyle(),
		UseImage: useImage,
		Status:   status,
	})
}
