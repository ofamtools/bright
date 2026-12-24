package app

import (
	"context"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/sysstats"
	"bright/internal/vt"
)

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
		if a.summarizer != nil {
			a.summarizer.stop()
		}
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
	want := "CPU 3%/28% 12c · RAM 1%/52% 36G · DSK 44%/926G │ "
	if row != want {
		t.Fatalf("rendered row = %q, want %q", row, want)
	}

	// Verify 1 TiB disk formats compactly as "1T".
	snap1T := sampleSysStatsSnapshot()
	snap1T.DiskTotalBytes = 1 << 40
	a.setSysStatsForTest(snap1T)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX = a.drawBottomLeftSysStats(1, y, 80, pal)
	row1T := readScreenRow(a, y, 1, endX)
	if !strings.Contains(row1T, "DSK 44%/1T") {
		t.Fatalf("expected compact 1T disk format, got %q", row1T)
	}
}

func TestSysStatsBarGracefulWidthDegradation(t *testing.T) {
	a, _ := newSysStatsTestApp(t, 120, 4)
	pal := render.DefaultPalette()
	a.setSysStatsForTest(sampleSysStatsSnapshot())
	y := 3

	// Full fit: CPU + RAM + DSK (49 cols)
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endFull := a.drawBottomLeftSysStats(1, y, 55, pal)
	fullRow := readScreenRow(a, y, 1, endFull)
	if !strings.Contains(fullRow, "CPU ") || !strings.Contains(fullRow, "RAM ") || !strings.Contains(fullRow, "DSK ") {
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
	snap.SysCPUPct = 30   // normal (< 75)
	snap.SysRAMPct = 82   // warn (>= 75, < 90)
	snap.DiskUsedPct = 95 // error (>= 90)
	a.setSysStatsForTest(snap)

	y := 3
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: 120, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	endX := a.drawBottomLeftSysStats(1, y, 80, pal)
	row := readScreenRow(a, y, 1, endX)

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

	// Error DSK: Rose bold.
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
