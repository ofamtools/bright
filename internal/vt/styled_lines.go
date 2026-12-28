package vt

import (
	"strings"
	"time"
)

// RowPlainText converts a terminal cell row into a plain string trimmed of trailing spaces,
// skipping wide-character continuation cells (Width == 0).
func RowPlainText(cells []Cell) string {
	var sb strings.Builder
	for _, c := range cells {
		if c.Width == 0 {
			continue
		}
		r := c.Rune
		if r == 0 {
			r = ' '
		}
		sb.WriteRune(r)
	}
	return strings.TrimRight(sb.String(), " ")
}

// StyledHistoryLines returns deep-copied styled cell rows and matching plain-text lines
// for all scrollback rows followed by the active visible grid, along with terminal
// dimensions, cursor coordinates (curY offset into the returned slices), and scrollback count.
func (t *Terminal) StyledHistoryLines() (styled [][]Cell, lines []string, cols, rows, curX, curY, scrollback int) {
	styled, lines, _, cols, rows, curX, curY, scrollback = t.StyledHistoryWithLinks()
	return styled, lines, cols, rows, curX, curY, scrollback
}

// StyledHistoryWithLinks returns deep-copied styled cell rows, plain-text lines, and the
// compact 1-based OSC 8 link table referenced by those rows.
func (t *Terminal) StyledHistoryWithLinks() (styled [][]Cell, lines []string, links []Link, cols, rows, curX, curY, scrollback int) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	scrollback = len(t.scrollback)
	grid := t.activeGrid()
	cols, rows = t.cols, t.rows
	curX, curY = t.curX, t.curY
	if t.syncMode && len(t.syncCells) == t.syncCols*t.syncRows && time.Since(t.syncStart) < 120*time.Millisecond {
		grid = t.syncCells
		cols, rows = t.syncCols, t.syncRows
		curX, curY = t.syncCurX, t.syncCurY
	}
	curY += scrollback

	total := scrollback + rows
	styled = make([][]Cell, 0, total)
	lines = make([]string, 0, total)

	for _, sbRow := range t.scrollback {
		cp := make([]Cell, len(sbRow))
		copy(cp, sbRow)
		styled = append(styled, cp)
		lines = append(lines, RowPlainText(cp))
	}
	for y := 0; y < rows; y++ {
		off := y * cols
		cp := make([]Cell, cols)
		copy(cp, grid[off:off+cols])
		styled = append(styled, cp)
		lines = append(lines, RowPlainText(cp))
	}
	links = t.links.Extract(func(remap func(uint32) uint32) {
		for _, row := range styled {
			remapCells(row, remap)
		}
	})
	return styled, lines, links, cols, rows, curX, curY, scrollback
}

// StyledLines returns a deep copy of all scrollback rows followed by active screen rows,
// preserving every cell's Rune, FG, BG, Attrs, and Width.
func (t *Terminal) StyledLines() [][]Cell {
	styled, _, _, _, _, _, _ := t.StyledHistoryLines()
	return styled
}

// SnapshotRows splits a flat Snapshot grid into deep-copied styled cell rows and
// matching plain-text lines (taking up to limit rows when limit > 0).
func SnapshotRows(snap Snapshot, limit int) ([][]Cell, []string) {
	if snap.Cols <= 0 || snap.Rows <= 0 || len(snap.Cells) < snap.Cols*snap.Rows {
		return nil, nil
	}
	take := snap.Rows
	if limit > 0 && limit < take {
		take = limit
	}
	styled := make([][]Cell, 0, take)
	lines := make([]string, 0, take)
	for y := 0; y < take; y++ {
		off := y * snap.Cols
		row := make([]Cell, snap.Cols)
		copy(row, snap.Cells[off:off+snap.Cols])
		styled = append(styled, row)
		lines = append(lines, RowPlainText(row))
	}
	return styled, lines
}
