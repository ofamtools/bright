package dotstrip

import (
	"strconv"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/pill"
)

// SubagentRows is the height of the line of subagents below the name of rec: 1 or 0. s is a
// page.Snapshot; one without the capability has no line.
func SubagentRows(rec domain.Record, s any) int {
	lines, ok := s.(page.SubagentLines)
	if !ok || rec.ID == "" || !lines.HasSubagentLine(rec) {
		return 0
	}
	return 1
}

// SubagentStamp changes when which rows have the line can have changed.
func SubagentStamp(s any) uint64 {
	if lines, ok := s.(page.SubagentLines); ok {
		return lines.SubagentStamp()
	}
	return 0
}

// DrawSubagents draws the line of the subagents of rec at (x, y), where the name of its row
// starts, within w cells on bg. It is the one way a page draws it. It returns the rows that
// the line takes, also when it has no marks.
func DrawSubagents(scr *render.Screen, x, y, w int, rec domain.Record, bg vt.Color, pal render.Palette, s any) int {
	lines, ok := s.(page.SubagentLines)
	if !ok || rec.ID == "" || w < 1 {
		return 0
	}
	line, ok := lines.SubagentLine(rec, pal)
	if !ok {
		return 0
	}
	if y < 0 || len(line.Marks.Marks) == 0 {
		return 1
	}
	below, belowW := "", 0
	if line.Below > 0 {
		below = " ›" + strconv.Itoa(line.Below)
		belowW = runewidth.StringWidth(below)
	}
	readout := ""
	if line.Readout != "" {
		readout = "  " + line.Readout
	}
	// The focused mark says what it is after the marks, which give it up to half of the line.
	room := w - belowW
	if readout != "" {
		room = max(room-runewidth.StringWidth(readout), min(room, max(1, w/2)))
	}
	marks := line.Marks
	marks.BG = bg
	res := pill.DrawMarks(scr.Core(), x, y, room, marks, pal)
	at := x + res.Cells
	if below != "" && at+belowW <= x+w {
		tone := pal.Muted
		if line.NeedsYou {
			tone = pal.SemanticColor("needs_input")
		}
		at = scr.DrawTruncated(at, y, belowW, below, tone, bg, 0)
	}
	if readout != "" && x+w-at > 6 {
		scr.DrawTruncated(at, y, x+w-at, readout, pal.TextDim, bg, 0)
	}
	return 1
}

// DrawSideSubagents is the line below a pane of the side list, from where its name starts,
// lit as the row above it.
func DrawSideSubagents(scr *render.Screen, r render.Rect, item page.SideNavItem, on bool, pal render.Palette, s any) {
	bg := pal.Surface
	switch {
	case on:
		bg = pal.FocusBg
	case item.Active:
		bg = pal.SurfaceHi
	}
	if bg != pal.Surface {
		scr.FillRect(r, ' ', pal.Text, bg, 0)
	}
	if on {
		scr.DrawTruncated(r.X, r.Y, 1, "▌", pal.Focus, bg, 0)
	}
	x := r.X + 3
	if item.BarTone != "" {
		scr.DrawTruncated(r.X+1, r.Y, 1, "▎", pal.SemanticColor(item.BarTone), bg, 0)
		x++
	}
	DrawSubagents(scr, x, r.Y, r.X+r.W-1-x, item.Record, bg, pal, s)
}
