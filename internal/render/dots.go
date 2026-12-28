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
	ByType     bool // one row for each noun kind, where dotstrip draws the strip
	PillBlocks bool // opt-out: restore legacy 3-cell filled pill blocks with space gaps
	MaxDots    int
	FocusIdx   int  // -1 when focus is on the owner
	Muted      bool // the owner row is dimmed: only a focused dot keeps its color
	RowBG      vt.Color
	Loading    bool
	ErrMsg     string
	EmptyHint  string
}

// DotKindLabel is the name of a noun kind as people read it.
func DotKindLabel(kind string) string {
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

// DrawDotDetail describes the focused dot on a line of its own.
func DrawDotDetail(s *Screen, x, y, maxW int, dot domain.DotSpec, pal Palette, rowBG vt.Color) int {
	right := x + maxW
	x = s.DrawText(x, y, right-x, "↳ ", pal.Muted, rowBG, 0)
	x = s.DrawBadge(x, y, right, DotKindLabel(dot.Kind), pal.Bg, pal.DotBlockBg(dot.Status, dot.Color), true)
	x = s.DrawText(x, y, right-x, " ", pal.Text, rowBG, 0)
	x = s.DrawTruncated(x, y, right-x, dot.Label, pal.Text, rowBG, vt.AttrBold)
	if dot.Status != "" {
		x = s.DrawText(x, y, right-x, " · "+dot.Status, pal.SemanticColor(dot.Status), rowBG, vt.AttrBold)
	}
	return s.DrawText(x, y, right-x, "   enter open · ; actions · esc clear", pal.Muted, rowBG, 0)
}
