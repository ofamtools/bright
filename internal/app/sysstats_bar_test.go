package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/sysstats"
	"ofam.dev/o-term/vt"
)

func init() {
	sysStatsSamplers.setAutoStart(false)
}

func newSysStatsTestApp(t *testing.T, width, height int) (*App, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(func() { m.StopAll() })

	disp := dispatch.New(st, cat, m, nil)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Dispatcher: disp,
	})
	t.Cleanup(func() {
		a.stopSysStats()
		a.StopPaneArchiver()
	})
	a.screen.Resize(width, height)
	a.reloadCache()
	return a, st
}

func readScreenRow(a *App, y, x0, x1 int) string {
	var b strings.Builder
	for x := x0; x < x1; x++ {
		c := a.screen.CellAt(x, y)
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return b.String()
}

func sampleSysStatsSnapshot() sysstats.Snapshot {
	return sysstats.Snapshot{
		HasCPU:         true,
		AppCPUPct:      3.2,
		SysCPUPct:      28.4,
		CPUCores:       12,
		HasRAM:         true,
		AppRAMPct:      1.1,
		SysRAMPct:      52.3,
		RAMTotalBytes:  36 << 30,
		AppRAMBytes:    400 << 20,
		SysRAMBytes:    19 << 30,
		HasDisk:        true,
		DiskUsedPct:    44.2,
		DiskUsedBytes:  409 << 30,
		DiskTotalBytes: 926 << 30,
		DiskFreeBytes:  517 << 30,
		DiskPath:       "/Users/test",
	}
}

func TestSysStatsBarThreeNumberFormatting(t *testing.T) {
	a, _ := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()
	a.setSysStatsForTest(sampleSysStatsSnapshot())

	y := 3
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX := a.drawBottomLeftSysStats(1, y, 80, pal)

	row := readScreenRow(a, y, 1, endX)
	want := "CPU 3%/28% 12c · RAM 1%/52% 36G · DSK 517G free │ "
	if row != want {
		t.Fatalf("rendered row = %q, want %q", row, want)
	}

	// Verify free-space formatting across logical units with no '%' shown for disk.
	diskCases := []struct {
		name      string
		freeBytes uint64
		wantSeg   string
	}{
		{name: "gigabytes", freeBytes: 517 << 30, wantSeg: "DSK 517G free"},
		{name: "megabytes", freeBytes: 512 << 20, wantSeg: "DSK 512M free"},
		{name: "terabyte_exact", freeBytes: 1 << 40, wantSeg: "DSK 1T free"},
		{name: "terabyte_fractional", freeBytes: uint64(1.5 * float64(1<<40)), wantSeg: "DSK 1.5T free"},
		{name: "kilobytes", freeBytes: 64 << 10, wantSeg: "DSK 64K free"},
		{name: "bytes", freeBytes: 512, wantSeg: "DSK 512B free"},
		{name: "zero", freeBytes: 0, wantSeg: "DSK 0B free"},
	}
	for _, tc := range diskCases {
		t.Run(tc.name, func(t *testing.T) {
			snap := sampleSysStatsSnapshot()
			snap.DiskFreeBytes = tc.freeBytes
			a.setSysStatsForTest(snap)
			a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
			end := a.drawBottomLeftSysStats(1, y, 80, pal)
			got := readScreenRow(a, y, 1, end)
			if !strings.Contains(got, tc.wantSeg) {
				t.Fatalf("rendered row = %q, want segment %q", got, tc.wantSeg)
			}
			dskPart := got[strings.Index(got, "DSK "):]
			if strings.Contains(dskPart, "%") {
				t.Fatalf("default disk segment should not contain '%%', got %q", dskPart)
			}
		})
	}
}

func TestSysStatsBarDiskFreeOptOutSetting(t *testing.T) {
	a, st := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()
	a.setSysStatsForTest(sampleSysStatsSnapshot())
	y := 3

	_, err := st.Upsert(context.Background(), "setting", "ui.sysstats_disk_free", map[string]any{"value": false})
	if err != nil {
		t.Fatalf("upsert ui.sysstats_disk_free=false: %v", err)
	}
	a.reloadCache()

	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX := a.drawBottomLeftSysStats(1, y, 80, pal)
	row := readScreenRow(a, y, 1, endX)
	want := "CPU 3%/28% 12c · RAM 1%/52% 36G · DSK 44%/926G │ "
	if row != want {
		t.Fatalf("opt-out rendered row = %q, want %q", row, want)
	}

	// Verify 1 TiB total disk formats compactly as "1T" in legacy % mode.
	snap1T := sampleSysStatsSnapshot()
	snap1T.DiskTotalBytes = 1 << 40
	a.setSysStatsForTest(snap1T)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX = a.drawBottomLeftSysStats(1, y, 80, pal)
	row1T := readScreenRow(a, y, 1, endX)
	if !strings.Contains(row1T, "DSK 44%/1T") {
		t.Fatalf("expected compact 1T disk format in opt-out mode, got %q", row1T)
	}

	// Re-enabling ui.sysstats_disk_free restores free-space format.
	_, err = st.Upsert(context.Background(), "setting", "ui.sysstats_disk_free", map[string]any{"value": true})
	if err != nil {
		t.Fatalf("upsert ui.sysstats_disk_free=true: %v", err)
	}
	a.reloadCache()
	a.setSysStatsForTest(sampleSysStatsSnapshot())
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX = a.drawBottomLeftSysStats(1, y, 80, pal)
	rowFree := readScreenRow(a, y, 1, endX)
	if !strings.Contains(rowFree, "DSK 517G free") {
		t.Fatalf("expected free-space format when re-enabled, got %q", rowFree)
	}
}

func TestSysStatsBarGracefulWidthDegradation(t *testing.T) {
	a, _ := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()
	a.setSysStatsForTest(sampleSysStatsSnapshot())
	y := 3

	// Full fit: CPU + RAM + DSK (50 cols)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endFull := a.drawBottomLeftSysStats(1, y, 55, pal)
	fullRow := readScreenRow(a, y, 1, endFull)
	if !strings.Contains(fullRow, "CPU ") || !strings.Contains(fullRow, "RAM ") || !strings.Contains(fullRow, "DSK 517G free") {
		t.Fatalf("expected all 3 segments at maxW=55, got %q", fullRow)
	}
	if endFull-1 > 55 {
		t.Fatalf("overflowed maxW=55: drew %d cells", endFull-1)
	}

	// Drop Disk first: maxW=40 fits CPU + RAM (34 cols)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endMed := a.drawBottomLeftSysStats(1, y, 40, pal)
	medRow := readScreenRow(a, y, 1, endMed)
	if !strings.Contains(medRow, "CPU ") || !strings.Contains(medRow, "RAM ") || strings.Contains(medRow, "DSK ") {
		t.Fatalf("expected CPU+RAM (no DSK) at maxW=40, got %q", medRow)
	}
	if endMed-1 > 40 {
		t.Fatalf("overflowed maxW=40: drew %d cells", endMed-1)
	}

	// Drop RAM next: maxW=22 fits CPU only (17 cols)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endSmall := a.drawBottomLeftSysStats(1, y, 22, pal)
	smallRow := readScreenRow(a, y, 1, endSmall)
	if !strings.Contains(smallRow, "CPU ") || strings.Contains(smallRow, "RAM ") || strings.Contains(smallRow, "DSK ") {
		t.Fatalf("expected CPU only at maxW=22, got %q", smallRow)
	}
	if endSmall-1 > 22 {
		t.Fatalf("overflowed maxW=22: drew %d cells", endSmall-1)
	}

	// Drop CPU when ultra-narrow: maxW=10 draws nothing and returns x unchanged.
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endTiny := a.drawBottomLeftSysStats(1, y, 10, pal)
	if endTiny != 1 {
		t.Fatalf("expected x unchanged (1) at maxW=10, got %d", endTiny)
	}
}

func TestSysStatsBarSemanticWarningColorsNeverUseFocus(t *testing.T) {
	a, st := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()

	// Configure custom thresholds via settings to verify setting wiring.
	_, err := st.Upsert(context.Background(), "setting", "ui.sys_stats_warn_pct", map[string]any{"value": 75})
	if err != nil {
		t.Fatalf("upsert warn setting: %v", err)
	}
	_, err = st.Upsert(context.Background(), "setting", "ui.sys_stats_error_pct", map[string]any{"value": 90})
	if err != nil {
		t.Fatalf("upsert error setting: %v", err)
	}
	a.reloadCache()

	snap := sampleSysStatsSnapshot()
	snap.SysCPUPct = 30            // normal (< 75)
	snap.SysRAMPct = 82            // warn (>= 75, < 90)
	snap.DiskUsedPct = 95          // error (>= 90)
	snap.DiskFreeBytes = 512 << 20 // still displays free space while coloring by DiskUsedPct
	a.setSysStatsForTest(snap)

	y := 3
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX := a.drawBottomLeftSysStats(1, y, 80, pal)
	row := readScreenRow(a, y, 1, endX)
	if !strings.Contains(row, "DSK 512M free") {
		t.Fatalf("expected free-space disk text in severity test, got %q", row)
	}

	cpuIdx := strings.Index(row, "CPU ")
	ramIdx := strings.Index(row, "RAM ")
	dskIdx := strings.Index(row, "DSK ")
	if cpuIdx < 0 || ramIdx < 0 || dskIdx < 0 {
		t.Fatalf("missing segment in %q", row)
	}

	// Normal CPU: Cyan label + TextDim value, not bold.
	cpuLabelCell := a.screen.CellAt(1+cpuIdx, y)
	cpuValCell := a.screen.CellAt(1+cpuIdx+4, y)
	if cpuLabelCell.FG != pal.Cyan || cpuValCell.FG != pal.TextDim || cpuLabelCell.Attrs&vt.AttrBold != 0 {
		t.Fatalf("normal CPU styling mismatch: label=%+v val=%+v", cpuLabelCell, cpuValCell)
	}

	// Warn RAM: Amber bold.
	ramLabelCell := a.screen.CellAt(1+ramIdx, y)
	ramValCell := a.screen.CellAt(1+ramIdx+4, y)
	if ramLabelCell.FG != pal.Amber || ramValCell.FG != pal.Amber || ramLabelCell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("warn RAM styling mismatch: label=%+v val=%+v", ramLabelCell, ramValCell)
	}

	// Error DSK: Rose bold (driven by DiskUsedPct even while displaying free space).
	dskLabelCell := a.screen.CellAt(1+dskIdx, y)
	dskValCell := a.screen.CellAt(1+dskIdx+4, y)
	if dskLabelCell.FG != pal.Rose || dskValCell.FG != pal.Rose || dskLabelCell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("error DSK styling mismatch: label=%+v val=%+v", dskLabelCell, dskValCell)
	}

	// Never use pal.Focus or pal.FocusBg anywhere on the stats strip.
	for cx := 1; cx < endX; cx++ {
		cell := a.screen.CellAt(cx, y)
		if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
			t.Fatalf("cell at x=%d illegally used Focus color: %+v", cx, cell)
		}
	}

	// Warn DSK: Amber bold when DiskUsedPct is between warn and error thresholds.
	snap.DiskUsedPct = 80
	snap.DiskFreeBytes = 120 << 30
	a.setSysStatsForTest(snap)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endWarn := a.drawBottomLeftSysStats(1, y, 80, pal)
	warnRow := readScreenRow(a, y, 1, endWarn)
	warnDskIdx := strings.Index(warnRow, "DSK 120G free")
	if warnDskIdx < 0 {
		t.Fatalf("missing warn DSK segment in %q", warnRow)
	}
	warnDskLabel := a.screen.CellAt(1+warnDskIdx, y)
	warnDskVal := a.screen.CellAt(1+warnDskIdx+4, y)
	if warnDskLabel.FG != pal.Amber || warnDskVal.FG != pal.Amber || warnDskLabel.Attrs&vt.AttrBold == 0 {
		t.Fatalf("warn DSK styling mismatch: label=%+v val=%+v", warnDskLabel, warnDskVal)
	}
}

func TestSysStatsBarRespectsDisabledSettingAndStopLifecycle(t *testing.T) {
	a, st := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()
	a.setSysStatsForTest(sampleSysStatsSnapshot())

	_, err := st.Upsert(context.Background(), "setting", "ui.sys_stats", map[string]any{"value": false})
	if err != nil {
		t.Fatalf("upsert ui.sys_stats: %v", err)
	}
	a.reloadCache()

	endX := a.drawBottomLeftSysStats(1, 3, 80, pal)
	if endX != 1 {
		t.Fatalf("expected drawBottomLeftSysStats to return x=1 when ui.sys_stats=false, got %d", endX)
	}

	// stopSysStats is idempotent and clears registry entry cleanly.
	a.stopSysStats()
	a.stopSysStats()
	if sysStatsSamplers.peek(a) != nil {
		t.Fatal("expected sysStatsSamplers entry removed after stopSysStats")
	}
}
