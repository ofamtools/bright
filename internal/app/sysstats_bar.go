package app

import (
	"ofam.dev/mabuchii/internal/domain"
	"sync"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-hostkit/sysstats"
	"ofam.dev/o-hostkit/sysstats/meters"
	"ofam.dev/o-term/vt"
)

// sysStatsTable binds each App to its encapsulated sysstats.Sampler without
// adding fields to App or uiState. Strictly encapsulated: zero exported fields,
// zero struct embedding.
type sysStatsTable struct {
	mu        sync.Mutex
	byApp     map[*App]*sysstats.Sampler
	autoStart bool
}

func newSysStatsTable() *sysStatsTable {
	return &sysStatsTable{byApp: map[*App]*sysstats.Sampler{}, autoStart: true}
}

func (t *sysStatsTable) setAutoStart(enabled bool) {
	t.mu.Lock()
	t.autoStart = enabled
	t.mu.Unlock()
}

func (t *sysStatsTable) autoStartEnabled() bool {
	t.mu.Lock()
	enabled := t.autoStart
	t.mu.Unlock()
	return enabled
}

func (t *sysStatsTable) peek(a *App) *sysstats.Sampler {
	t.mu.Lock()
	s := t.byApp[a]
	t.mu.Unlock()
	return s
}

func (t *sysStatsTable) getOrCreate(a *App, create func() *sysstats.Sampler) (*sysstats.Sampler, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.byApp[a]; ok {
		return s, false
	}
	s := create()
	t.byApp[a] = s
	return s, true
}

func (t *sysStatsTable) set(a *App, s *sysstats.Sampler) *sysstats.Sampler {
	t.mu.Lock()
	prev := t.byApp[a]
	if s == nil {
		delete(t.byApp, a)
	} else {
		t.byApp[a] = s
	}
	t.mu.Unlock()
	return prev
}

func (t *sysStatsTable) remove(a *App) *sysstats.Sampler {
	t.mu.Lock()
	s := t.byApp[a]
	delete(t.byApp, a)
	t.mu.Unlock()
	return s
}

var sysStatsSamplers = newSysStatsTable()

// sysStatsColors selects semantic label/value colors without ever using pal.Focus.
func sysStatsColors(pct float64, warnPct, errPct int, pal render.Palette) (labelFG, valFG vt.Color, attrs vt.Attr) {
	switch {
	case pct >= float64(errPct):
		return pal.Rose, pal.Rose, vt.AttrBold
	case pct >= float64(warnPct):
		return pal.Amber, pal.Amber, vt.AttrBold
	default:
		return pal.Cyan, pal.TextDim, 0
	}
}

func (a *App) sysStatsSnapshot() (sysstats.Snapshot, bool) {
	if s := sysStatsSamplers.peek(a); s != nil {
		return s.Snapshot(), true
	}
	if !sysStatsSamplers.autoStartEnabled() || domain.Env("NO_EXEC") == "1" {
		return sysstats.Snapshot{}, false
	}
	s, created := sysStatsSamplers.getOrCreate(a, func() *sysstats.Sampler {
		sampler := sysstats.New(a.ui.systemInterval())
		sampler.SetOnUpdate(a.markDirty)
		return sampler
	})
	if created {
		s.Start()
	}
	return s.Snapshot(), true
}

func (a *App) setSysStatsForTest(snap sysstats.Snapshot) {
	if prev := sysStatsSamplers.set(a, sysstats.WithDeterministic(snap)); prev != nil {
		prev.Stop()
	}
}

// stopSysStats stops and releases this App's background system stats sampler.
// Wire in App.Run defer alongside a.StopPaneArchiver():
//
//	a.stopSysStats()
func (a *App) stopSysStats() {
	if s := sysStatsSamplers.remove(a); s != nil {
		s.Stop()
	}
}

// dropSysStats lets the sampler end by itself, because Stop waits for the measurement at hand.
func (a *App) dropSysStats() {
	if s := sysStatsSamplers.remove(a); s != nil {
		go s.Stop()
	}
}

// drawBottomLeftSysStats renders Mabuchii-vs-host CPU, RAM, and Disk telemetry at
// the bottom-left of the status bar within maxW cells, degrading gracefully on
// narrow screens (dropping Disk -> RAM -> CPU). Returns the updated x cursor.
// Wire in App.drawBottomBar right after the searchEditing early return:
//
//	x = a.drawBottomLeftSysStats(x, y, max(0, sw-x-24), pal)
func (a *App) drawBottomLeftSysStats(x, y, maxW int, pal render.Palette) int {
	if a == nil || a.screen == nil || maxW <= 0 {
		return x
	}
	if !a.ui.settingBool("ui.sys_stats", true) {
		return x
	}
	snap, ok := a.sysStatsSnapshot()
	if !ok {
		return x
	}
	diskFree := a.ui.settingBool("ui.sysstats_disk_free", true)
	fitted := meters.Fit(meters.Of(snap, diskFree), maxW)
	if len(fitted) == 0 {
		return x
	}

	warnPct, errPct := meters.Thresholds(
		a.ui.settingInt("ui.sys_stats_warn_pct", meters.DefaultWarnPct),
		a.ui.settingInt("ui.sys_stats_error_pct", meters.DefaultErrorPct),
	)

	limit := x + maxW
	cx := x
	for i, seg := range fitted {
		if i > 0 {
			cx = a.screen.DrawText(cx, y, limit-cx, meters.Separator, pal.Muted, pal.Surface, 0)
		}
		labelFG, valFG, attrs := sysStatsColors(seg.Severity(), warnPct, errPct, pal)
		start := cx
		cx = a.screen.DrawText(cx, y, limit-cx, seg.Label(), labelFG, pal.Surface, attrs)
		cx = a.screen.DrawText(cx, y, limit-cx, seg.Value(), valFG, pal.Surface, attrs)
		if a.ui.systemInNavigation() {
			a.screen.AddHit(render.HitZone{Rect: render.Rect{X: start, Y: y, W: cx - start, H: 1}, Scope: "shell", Kind: "badge", ID: "meters", Index: seg.Part()})
		}
	}
	cx = a.screen.DrawText(cx, y, limit-cx, meters.End, pal.Muted, pal.Surface, 0)
	return cx
}
