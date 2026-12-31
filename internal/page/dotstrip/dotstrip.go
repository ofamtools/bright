// Package dotstrip draws the dots of a record in the room that a page has for them: one row
// for each noun kind or one row for all, and a line about the focused dot.
package dotstrip

import (
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/pill"
)

type group struct {
	Kind  string
	Start int
	Dots  []domain.DotSpec
}

func groupByKind(dots []domain.DotSpec) []group {
	var groups []group
	for start, i := 0, 0; i < len(dots); i++ {
		if i+1 == len(dots) || dots[i+1].Kind != dots[i].Kind {
			groups = append(groups, group{Kind: dots[i].Kind, Start: start, Dots: dots[start : i+1]})
			start = i + 1
		}
	}
	return groups
}

func toPills(dots []domain.DotSpec, pal render.Palette, opts render.DotRenderOptions, baseIdx int) ([]pill.Pill, pill.Style, pill.StripOptions) {
	st := pill.Style{Variant: pill.VariantCompact, RowBG: opts.RowBG, Gap: -1, OverflowFmt: " +%d", ScrollLeft: "‹"}
	switch {
	case opts.Style == domain.DotStyleLabels:
		st.Variant, st.Gap, st.ScrollLeft = pill.VariantBadge, 1, "‹ "
	case opts.PillBlocks:
		st.Variant, st.Gap, st.ScrollLeft = pill.VariantBlock, 1, "‹ "
	}
	limit := opts.MaxDots
	if limit <= 0 {
		limit = 8
	}
	items := make([]pill.Pill, len(dots))
	for i, d := range dots {
		p := pill.Pill{
			Icon:       d.Glyph,
			BG:         pal.DotBlockBg(d.Status, d.Color),
			Focused:    i == opts.FocusIdx,
			Emphasized: render.DotStatusEmphasized(d.Status),
			Muted:      opts.Muted,
			Hit:        render.HitZone{Scope: "page", Kind: "dot", ID: d.Ref.String(), Index: baseIdx + i},
		}
		if opts.Style == domain.DotStyleLabels {
			p.Icon, p.Label, p.MaxWidth = "●", d.Label, 20
		}
		items[i] = p
	}
	return items, st, pill.StripOptions{MaxItems: min(limit, 24), FocusIdx: opts.FocusIdx}
}

func drawRow(s *render.Screen, x, y, maxW int, dots []domain.DotSpec, pal render.Palette, opts render.DotRenderOptions, baseIdx int) int {
	if s == nil || opts.Style == domain.DotStyleOff || maxW <= 0 {
		return x
	}
	switch {
	case opts.ErrMsg != "":
		return s.DrawText(x, y, maxW, "! Dots unavailable: "+opts.ErrMsg, pal.Rose, opts.RowBG, vt.AttrBold)
	case opts.Loading:
		return s.DrawText(x, y, maxW, "··· loading dots", pal.Muted, opts.RowBG, vt.AttrItalic)
	case len(dots) == 0:
		return s.DrawText(x, y, maxW, opts.EmptyHint, pal.Muted, opts.RowBG, vt.AttrItalic)
	}
	items, st, sopts := toPills(dots, pal, opts, baseIdx)
	endX, _ := pill.DrawStrip(s.Core(), x, y, maxW, items, st, sopts, pal)
	return endX
}

// Rows reports how many rows the dot strip itself occupies (excluding any focused
// detail line): 0 when hidden/errored/empty, 1 in line layout or loading, or one row per
// contiguous noun-kind group in by_type layout.
func Rows(dots []domain.DotSpec, opts render.DotRenderOptions) int {
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if opts.Loading {
		return 1
	}
	if len(dots) == 0 {
		return 0
	}
	if opts.ByType {
		return len(groupByKind(dots))
	}
	return 1
}

// Draw paints the dot strip across up to maxRows rows: one row per noun type when opts.ByType
// (and maxRows >= 2), or a single horizontal strip. It returns the number of rows drawn.
func Draw(s *render.Screen, x, y, maxW, maxRows int, dots []domain.DotSpec, pal render.Palette, opts render.DotRenderOptions) int {
	if opts.Style == domain.DotStyleOff || maxRows <= 0 {
		return 0
	}
	if opts.ErrMsg != "" || opts.Loading || len(dots) == 0 {
		if len(dots) == 0 && opts.ErrMsg == "" && !opts.Loading && opts.EmptyHint == "" {
			return 0
		}
		drawRow(s, x, y, maxW, dots, pal, opts, 0)
		return 1
	}
	if !opts.ByType || maxRows == 1 {
		rowOpts := opts
		rowOpts.ByType = false
		drawRow(s, x, y, maxW, dots, pal, rowOpts, 0)
		return 1
	}

	groups := groupByKind(dots)
	gStart, gEnd, hasMore := 0, len(groups), false
	if len(groups) > maxRows {
		vis, focusGroup := max(1, maxRows-1), 0
		for i, g := range groups {
			if opts.FocusIdx >= g.Start && opts.FocusIdx < g.Start+len(g.Dots) {
				focusGroup = i
				break
			}
		}
		gStart = max(0, min(focusGroup-vis+1, len(groups)-vis))
		gEnd, hasMore = gStart+vis, true
	}

	minDotsW, gap := 1, 2
	if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
		minDotsW = 3
	}
	if maxW < 20 {
		gap = 1
	}
	labelW := 0
	for _, g := range groups[gStart:gEnd] {
		labelW = max(labelW, runewidth.StringWidth(domain.HumanKind(g.Kind)))
	}
	labelW = min(labelW, 12, max(4, maxW/3))
	showLabel := maxW >= 10 && maxW-labelW-gap >= minDotsW
	if !showLabel && maxW >= 8 {
		if shrunk := maxW - gap - minDotsW; shrunk >= 4 {
			labelW, showLabel = min(labelW, shrunk), true
		}
	}

	for gi := gStart; gi < gEnd; gi++ {
		g, rowY, localFocus := groups[gi], y+(gi-gStart), -1
		if opts.FocusIdx >= g.Start && opts.FocusIdx < g.Start+len(g.Dots) {
			localFocus = opts.FocusIdx - g.Start
		}
		dotsX := x
		if showLabel {
			lblFG, lblAttr := pal.Muted, vt.Attr(0)
			if localFocus >= 0 && !opts.Muted {
				lblFG, lblAttr = pal.Text, vt.AttrBold
			}
			s.DrawTruncated(x, rowY, labelW, domain.HumanKind(g.Kind), lblFG, opts.RowBG, lblAttr)
			dotsX = x + labelW + gap
		}
		rowOpts := opts
		rowOpts.ByType, rowOpts.FocusIdx, rowOpts.EmptyHint = false, localFocus, ""
		drawRow(s, dotsX, rowY, maxW-(dotsX-x), g.Dots, pal, rowOpts, g.Start)
	}
	drawn := gEnd - gStart
	if hasMore && drawn < maxRows {
		s.DrawTruncated(x, y+drawn, maxW, "… +"+strconv.Itoa(len(groups)-drawn)+" more", pal.Muted, opts.RowBG, vt.AttrItalic)
		drawn++
	}
	return drawn
}

// DrawBar draws the strip as Draw does, on the bar that shows that the strip as a whole has the focus.
func DrawBar(s *render.Screen, x, y, maxW, maxRows int, dots []domain.DotSpec, pal render.Palette, opts render.DotRenderOptions) int {
	hint := page.JoinHints(page.Hint("browse", "enter"), page.Hint("leave", "esc"))
	rows := Rows(dots, opts)
	if opts.ErrMsg != "" || (len(dots) == 0 && opts.EmptyHint != "") {
		rows = 1
	}
	rows = min(maxRows, rows)
	opts.RowBG = pal.FocusBg
	for dy := range rows {
		s.FillRect(render.Rect{X: x, Y: y + dy, W: maxW, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		if x > 0 {
			s.SetCell(x-1, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
		}
	}
	if rows > 1 {
		if hintW := runewidth.StringWidth(hint); maxW > hintW+16 {
			defer s.DrawTruncated(x+maxW-hintW, y, hintW, hint, pal.Focus, pal.FocusBg, vt.AttrBold)
		}
		return Draw(s, x, y, maxW, rows, dots, pal, opts)
	}
	if rows == 1 {
		if end := drawRow(s, x, y, maxW, dots, pal, opts, 0); end+2 < x+maxW {
			s.DrawTruncated(end+2, y, x+maxW-(end+2), hint, pal.Focus, pal.FocusBg, vt.AttrBold)
		}
	}
	return max(0, rows)
}

// RecordRows reports how many vertical lines a record's inline dot strip needs.
func RecordRows(rec domain.Record, s page.Snapshot) int {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return 0
	}
	dots, opts := s.Dots(rec)
	strip := Rows(dots, opts)
	if strip > 0 && dotFocused(dots, opts) && !opts.Loading {
		return strip + 1
	}
	return strip
}

// PadLines returns newlines reserving rows vertical lines in a wrapped text spacer.
func PadLines(rows int) string {
	if rows <= 1 {
		return ""
	}
	return strings.Repeat("\n", rows-1)
}

// HoldsFocus reports whether the focused dot is one of rec's own.
func HoldsFocus(rec domain.Record, s page.Snapshot) bool {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return false
	}
	dots, opts := s.Dots(rec)
	return dotFocused(dots, opts) && !opts.Loading
}

func dotFocused(dots []domain.DotSpec, opts render.DotRenderOptions) bool {
	return opts.FocusIdx >= 0 && opts.FocusIdx < len(dots)
}

// DrawRecordStrip paints only rec's dot strip rows (no focused detail line).
func DrawRecordStrip(scr *render.Screen, x, y, w, maxRows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) int {
	if maxRows <= 0 || s == nil || rec.Kind == "" || rec.ID == "" || w < 1 {
		return 0
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	return Draw(scr, x, y, w, maxRows, dots, pal, opts)
}

// DrawRecord paints rec's dot strip within rows, plus the focused dot's detail line when focused.
func DrawRecord(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) {
	if rows <= 0 || s == nil || rec.Kind == "" || rec.ID == "" || w < 1 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	hasDetail := rows >= 2 && dotFocused(dots, opts) && !opts.Loading
	stripBudget := rows
	if hasDetail {
		stripBudget--
	}
	drawn := Draw(scr, x, y, w, stripBudget, dots, pal, opts)
	if hasDetail {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(scr, x, y+drawn, w, dot, pal, bg)
		}
	}
}

// DrawRecordIn draws rec's inline dot strip clamped to r.H vertical rows.
func DrawRecordIn(scr *render.Screen, r render.Rect, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) int {
	rows := min(r.H, RecordRows(rec, s))
	if rows <= 0 || r.W < 1 {
		return 0
	}
	DrawRecord(scr, r.X, r.Y, r.W, rows, rec, bg, pal, s)
	return rows
}
