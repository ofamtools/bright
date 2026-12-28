package app

import (
	"fmt"
	"math"
	"os"
	"sync"

	"bright/internal/render"
	"bright/internal/sysstats"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	defaultSysStatsWarnPct  = 80
	defaultSysStatsErrorPct = 92

	sysStatsSegSep = " · "
	sysStatsEndSep = " │ "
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

// sysStatsSegment is one formatted bottom-bar telemetry chunk (CPU, RAM, or Disk).
type sysStatsSegment struct {
	label       string
	value       string
	severityPct float64
	part        int // which part of the System page shows more
}

func roundSysStatsPct(v float64) int {
	return int(math.Round(sysstats.ClampPct(v)))
}

func formatSysStatsSegments(snap sysstats.Snapshot, diskFree bool) []sysStatsSegment {
	segs := make([]sysStatsSegment, 0, 3)
	if snap.HasCPU {
		val := fmt.Sprintf("%d%%/%d%%", roundSysStatsPct(snap.AppCPUPct), roundSysStatsPct(snap.SysCPUPct))
		if snap.CPUCores > 0 {
			val += fmt.Sprintf(" %dc", snap.CPUCores)
		}
		segs = append(segs, sysStatsSegment{
			label:       "CPU ",
			value:       val,
			severityPct: max(snap.AppCPUPct, snap.SysCPUPct),
		})
	}
	if snap.HasRAM {
		val := fmt.Sprintf("%d%%/%d%%", roundSysStatsPct(snap.AppRAMPct), roundSysStatsPct(snap.SysRAMPct))
		if snap.RAMTotalBytes > 0 {
			val += " " + sysstats.FormatBytesCompact(snap.RAMTotalBytes)
		}
		segs = append(segs, sysStatsSegment{
			label:       "RAM ",
			value:       val,
			severityPct: max(snap.AppRAMPct, snap.SysRAMPct),
			part:        1,
		})
	}
	if snap.HasDisk {
		var val string
		if diskFree {
			val = sysstats.FormatBytesCompact(snap.DiskFreeBytes) + " free"
		} else {
			val = fmt.Sprintf("%d%%", roundSysStatsPct(snap.DiskUsedPct))
			if snap.DiskTotalBytes > 0 {
				val += "/" + sysstats.FormatBytesCompact(snap.DiskTotalBytes)
			}
		}
		segs = append(segs, sysStatsSegment{
			label:       "DSK ",
			value:       val,
			severityPct: snap.DiskUsedPct,
			part:        2,
		})
	}
	return segs
}

// fitSysStatsSegments drops trailing segments (Disk first, then RAM, then CPU)
// until the rendered segments plus trailing divider fit strictly within maxW.
func fitSysStatsSegments(segs []sysStatsSegment, maxW int) []sysStatsSegment {
	if len(segs) == 0 || maxW <= 0 {
		return nil
	}
	sepW := runewidth.StringWidth(sysStatsSegSep)
	endW := runewidth.StringWidth(sysStatsEndSep)
	for n := len(segs); n >= 1; n-- {
		totalW := endW
		for i := 0; i < n; i++ {
			if i > 0 {
				totalW += sepW
			}
			totalW += runewidth.StringWidth(segs[i].label) + runewidth.StringWidth(segs[i].value)
		}
		if totalW <= maxW {
			return segs[:n]
		}
	}
	return nil
}

func sysStatsThresholds(warnPct, errPct int) (int, int) {
	if warnPct <= 0 || warnPct > 100 {
		warnPct = defaultSysStatsWarnPct
	}
	if errPct <= 0 || errPct > 100 {
		errPct = defaultSysStatsErrorPct
	}
	if errPct < warnPct {
		errPct = warnPct
	}
	return warnPct, errPct
}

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
	if !sysStatsSamplers.autoStartEnabled() || os.Getenv("BRIGHT_NO_EXEC") == "1" {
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

// drawBottomLeftSysStats renders Bright-vs-host CPU, RAM, and Disk telemetry at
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
	fitted := fitSysStatsSegments(formatSysStatsSegments(snap, diskFree), maxW)
	if len(fitted) == 0 {
		return x
	}

	warnPct, errPct := sysStatsThresholds(
		a.ui.settingInt("ui.sys_stats_warn_pct", defaultSysStatsWarnPct),
		a.ui.settingInt("ui.sys_stats_error_pct", defaultSysStatsErrorPct),
	)

	limit := x + maxW
	cx := x
	for i, seg := range fitted {
		if i > 0 {
			cx = a.screen.DrawText(cx, y, limit-cx, sysStatsSegSep, pal.Muted, pal.Surface, 0)
		}
		labelFG, valFG, attrs := sysStatsColors(seg.severityPct, warnPct, errPct, pal)
		start := cx
		cx = a.screen.DrawText(cx, y, limit-cx, seg.label, labelFG, pal.Surface, attrs)
		cx = a.screen.DrawText(cx, y, limit-cx, seg.value, valFG, pal.Surface, attrs)
		if a.ui.systemInNavigation() {
			a.screen.AddHit(render.HitZone{Rect: render.Rect{X: start, Y: y, W: cx - start, H: 1}, Scope: "shell", Kind: "badge", ID: "meters", Index: seg.part})
		}
	}
	cx = a.screen.DrawText(cx, y, limit-cx, sysStatsEndSep, pal.Muted, pal.Surface, 0)
	return cx
}
