package render

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/vt"
	"github.com/mattn/go-runewidth"
)

type DotRenderOptions struct {
	Style      domain.DotStyle
	Layout     domain.DotLayout // by_type breaks into one row per noun kind; empty/line draws one horizontal strip
	PillBlocks bool             // opt-out: restore legacy 3-cell filled pill blocks with space gaps
	MaxDots    int
	FocusIdx   int  // -1 when focus is on the owner
	Muted      bool // the owner row is dimmed: only a focused dot keeps its color
	RowBG      vt.Color
	Loading    bool
	ErrMsg     string
	EmptyHint  string
}

func dotKindLabel(kind string) string {
	parts := strings.Split(kind, "_")
	for i, part := range parts {
		r := []rune(part)
		if len(r) == 2 {
			parts[i] = strings.ToUpper(part)
		} else if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
			parts[i] = string(r)
		}
	}
	return strings.Join(parts, " ")
}

// DotStripRows reports how many rows the dot strip itself occupies (excluding any focused
// detail line): 0 when hidden/errored/empty, 1 in line layout or loading, or one row per
// contiguous noun-kind group in by_type layout.
func DotStripRows(dots []domain.DotSpec, opts DotRenderOptions) int {
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if opts.Loading {
		return 1
	}
	if len(dots) == 0 {
		return 0
	}
	if opts.Layout == domain.DotLayoutByType {
		return len(domain.GroupDotsByKind(dots))
	}
	return 1
}

// DotStatusEmphasized reports whether a dot's status warrants a filled background
// chip (alert/attention states) rather than a plain foreground-colored noun icon.
func DotStatusEmphasized(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "needs_input", "blocked", "failed", "failing", "error":
		return true
	default:
		return false
	}
}

// DotGlyphRune keeps each dot icon exactly one cell wide.
func DotGlyphRune(raw string) rune {
	r, size := utf8.DecodeRuneInString(strings.TrimSpace(raw))
	if size == 0 {
		return ' '
	}
	if runewidth.RuneWidth(r) != 1 {
		return '•'
	}
	return r
}

// dotWindow reduces the number of visible items until the icons/labels, gaps
// and overflow indicators fit, keeping the focused item in view.
func dotWindow(dots []domain.DotSpec, width int, opts DotRenderOptions) (int, int, string) {
	limit := opts.MaxDots
	if limit <= 0 {
		limit = 8
	}
	focus := opts.FocusIdx
	if focus >= len(dots) {
		focus = -1
	}
	maxFit := min(limit, 24, len(dots), width)
	if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
		maxFit = min(limit, 24, len(dots), (width+1)/4)
	}
	for n := maxFit; n > 0; n-- {
		start := max(0, focus-n+1)
		end := start + n
		var need int
		switch {
		case opts.Style == domain.DotStyleLabels:
			need = -2
			for i := start; i < end; i++ {
				need += 4 + min(20, runewidth.StringWidth(dots[i].Label))
				if i == focus {
					need++
				}
			}
		case opts.PillBlocks:
			need = 4*n - 1
		default:
			need = n
		}
		if start > 0 {
			if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
				need += 2
			} else {
				need++
			}
		}
		suffix := ""
		if end < len(dots) {
			suffix = " +" + strconv.Itoa(len(dots)-end)
			need += len(suffix)
		}
		if need <= width || n == 1 {
			return start, end, suffix
		}
	}
	return 0, 0, ""
}

// DotStripWidth returns the exact cell width DrawDotStrip will occupy within maxW.
func DotStripWidth(dots []domain.DotSpec, maxW int, opts DotRenderOptions) int {
	minW := 1
	if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
		minW = 3
	}
	if opts.Style == domain.DotStyleOff || maxW < minW || opts.ErrMsg != "" || opts.Loading || len(dots) == 0 {
		return 0
	}
	start, end, suffix := dotWindow(dots, maxW, opts)
	if end <= start {
		return 0
	}
	w := 0
	if start > 0 {
		if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
			if maxW >= 5 {
				w += 2
			}
		} else if maxW >= 2 {
			w++
		}
	}
	focus := opts.FocusIdx
	switch {
	case opts.Style == domain.DotStyleLabels:
		for i := start; i < end; i++ {
			lw := runewidth.StringWidth(runewidth.Truncate(dots[i].Label, 20, "…"))
			if i == focus {
				w += 4 + lw
				if i+1 < end {
					w++
				}
			} else {
				w += 2 + lw
				if i+1 < end {
					w += 2
				}
			}
		}
	case opts.PillBlocks:
		n := end - start
		w += 4*n - 1
	default:
		w += end - start
	}
	if len(suffix) <= maxW-w {
		w += len(suffix)
	}
	return min(maxW, w)
}

func DrawDotStrip(s *Screen, x, y, maxW int, dots []domain.DotSpec, pal Palette, opts DotRenderOptions) int {
	minW := 1
	if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
		minW = 3
	}
	if opts.Style == domain.DotStyleOff || maxW < minW {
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
	start, end, suffix := dotWindow(dots, maxW, opts)
	right := x + maxW
	draw := func(text string, fg, bg vt.Color, attrs vt.Attr) { x = s.DrawText(x, y, right-x, text, fg, bg, attrs) }
	if start > 0 {
		if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
			if maxW >= 5 {
				draw("‹ ", pal.Muted, opts.RowBG, 0)
			}
		} else if maxW >= 2 {
			draw("‹", pal.Muted, opts.RowBG, 0)
		}
	}
	for i := start; i < end; i++ {
		dot := dots[i]
		dotX := x
		color := pal.DotBlockBg(dot.Status, dot.Color)
		focused := i == opts.FocusIdx
		if focused {
			color = pal.Focus
		} else if opts.Muted {
			color = pal.Muted
		}
		gap := ""
		s.beginComposite()
		switch {
		case opts.Style == domain.DotStyleLabels:
			label := runewidth.Truncate(dot.Label, 20, "…")
			if focused {
				draw(" ● "+label+" ", pal.Bg, color, vt.AttrBold)
				gap = " "
			} else {
				draw("● ", color, opts.RowBG, 0)
				labelCol := pal.TextDim
				if opts.Muted {
					labelCol = pal.Muted
				}
				draw(label, labelCol, opts.RowBG, 0)
				gap = "  "
			}
		case opts.PillBlocks:
			draw(" "+string(DotGlyphRune(dot.Glyph))+" ", pal.Bg, color, vt.AttrBold)
			gap = " "
		default:
			glyph := string(DotGlyphRune(dot.Glyph))
			if focused || DotStatusEmphasized(dot.Status) && !opts.Muted {
				draw(glyph, pal.Bg, color, vt.AttrBold)
			} else {
				draw(glyph, color, opts.RowBG, vt.AttrBold)
			}
		}
		dotW := x - dotX
		if i+1 < end && gap != "" {
			draw(gap, pal.Muted, opts.RowBG, 0)
		}
		s.endComposite()
		if dotW > 0 {
			s.recordDotIndicator(dot, Rect{X: dotX, Y: y, W: dotW, H: 1})
		}
	}
	if len(suffix) <= right-x {
		draw(suffix, pal.Muted, opts.RowBG, 0)
	}
	return x
}

// DrawDotStripLines paints the dot strip across up to maxRows rows, breaking out one row
// per noun type when opts.Layout == domain.DotLayoutByType (and maxRows >= 2), or drawing
// a single horizontal strip otherwise. Returns the number of vertical rows drawn.
func DrawDotStripLines(s *Screen, x, y, maxW, maxRows int, dots []domain.DotSpec, pal Palette, opts DotRenderOptions) int {
	if opts.Style == domain.DotStyleOff || maxRows <= 0 {
		return 0
	}
	if opts.ErrMsg != "" || opts.Loading {
		DrawDotStrip(s, x, y, maxW, dots, pal, opts)
		return 1
	}
	if len(dots) == 0 {
		if opts.EmptyHint != "" {
			DrawDotStrip(s, x, y, maxW, dots, pal, opts)
			return 1
		}
		return 0
	}
	if opts.Layout != domain.DotLayoutByType || maxRows == 1 {
		rowOpts := opts
		rowOpts.Layout = domain.DotLayoutLine
		DrawDotStrip(s, x, y, maxW, dots, pal, rowOpts)
		return 1
	}

	groups := domain.GroupDotsByKind(dots)
	if len(groups) == 0 {
		return 0
	}
	gStart, gEnd := 0, len(groups)
	hasMore := false
	if len(groups) > maxRows {
		vis := max(1, maxRows-1)
		focusGroup := 0
		if opts.FocusIdx >= 0 && opts.FocusIdx < len(dots) {
			for i, g := range groups {
				if opts.FocusIdx >= g.Start && opts.FocusIdx < g.Start+len(g.Dots) {
					focusGroup = i
					break
				}
			}
		}
		gStart = max(0, min(focusGroup-vis+1, len(groups)-vis))
		gEnd = gStart + vis
		hasMore = true
	}

	minDotsW := 1
	if opts.Style == domain.DotStyleLabels || opts.PillBlocks {
		minDotsW = 3
	}
	gap := 2
	if maxW < 20 {
		gap = 1
	}
	labelW := 0
	for _, g := range groups[gStart:gEnd] {
		labelW = max(labelW, runewidth.StringWidth(dotKindLabel(g.Kind)))
	}
	labelW = min(labelW, 12, max(4, maxW/3))
	showLabel := maxW >= 10 && maxW-labelW-gap >= minDotsW
	if !showLabel && maxW >= 8 {
		if shrunk := maxW - gap - minDotsW; shrunk >= 4 {
			labelW = min(labelW, shrunk)
			showLabel = true
		}
	}

	for gi := gStart; gi < gEnd; gi++ {
		g := groups[gi]
		rowY := y + (gi - gStart)
		localFocus := -1
		if opts.FocusIdx >= g.Start && opts.FocusIdx < g.Start+len(g.Dots) {
			localFocus = opts.FocusIdx - g.Start
		}
		dotsX := x
		if showLabel {
			lblFG, lblAttr := pal.Muted, vt.Attr(0)
			if localFocus >= 0 && !opts.Muted {
				lblFG, lblAttr = pal.Text, vt.AttrBold
			}
			s.DrawTruncated(x, rowY, labelW, dotKindLabel(g.Kind), lblFG, opts.RowBG, lblAttr)
			dotsX = x + labelW + gap
		}
		rowOpts := opts
		rowOpts.Layout = domain.DotLayoutLine
		rowOpts.FocusIdx = localFocus
		rowOpts.EmptyHint = ""
		DrawDotStrip(s, dotsX, rowY, maxW-(dotsX-x), g.Dots, pal, rowOpts)
	}
	drawn := gEnd - gStart
	if hasMore && drawn < maxRows {
		hidden := len(groups) - (gEnd - gStart)
		s.DrawTruncated(x, y+drawn, maxW, "… +"+strconv.Itoa(hidden)+" more", pal.Muted, opts.RowBG, vt.AttrItalic)
		drawn++
	}
	return drawn
}

// DrawDotDetail describes the focused dot on a line of its own.
func DrawDotDetail(s *Screen, x, y, maxW int, dot domain.DotSpec, pal Palette, rowBG vt.Color) int {
	right := x + maxW
	x = s.DrawText(x, y, right-x, "↳ ", pal.Muted, rowBG, 0)
	x = s.DrawBadge(x, y, right, dotKindLabel(dot.Kind), pal.Bg, pal.DotBlockBg(dot.Status, dot.Color), true)
	x = s.DrawText(x, y, right-x, " ", pal.Text, rowBG, 0)
	x = s.DrawTruncated(x, y, right-x, dot.Label, pal.Text, rowBG, vt.AttrBold)
	if dot.Status != "" {
		x = s.DrawText(x, y, right-x, " · "+dot.Status, pal.SemanticColor(dot.Status), rowBG, vt.AttrBold)
	}
	return s.DrawText(x, y, right-x, "   enter open · ; actions · esc clear", pal.Muted, rowBG, 0)
}
