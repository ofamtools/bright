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
	Style     domain.DotStyle
	MaxDots   int
	FocusIdx  int // -1 when focus is on the owner
	RowBG     vt.Color
	Loading   bool
	ErrMsg    string
	EmptyHint string
}

// DotGlyphRune keeps the centre of each block exactly one cell wide.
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

// dotWindow reduces the number of visible items until the labels, gaps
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
	for n := min(limit, 24, len(dots), (width+1)/4); n > 0; n-- {
		start := max(0, focus-n+1)
		end := start + n
		need := 4*n - 1
		if opts.Style == domain.DotStyleLabels {
			need = -2
			for i := start; i < end; i++ {
				need += 4 + min(20, runewidth.StringWidth(dots[i].Label))
				if i == focus {
					need++
				}
			}
		}
		if start > 0 {
			need += 2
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

func DrawDotStrip(s *Screen, x, y, maxW int, dots []domain.DotSpec, pal Palette, opts DotRenderOptions) int {
	if opts.Style == domain.DotStyleOff || maxW < 3 {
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
	if start > 0 && maxW >= 5 {
		draw("‹ ", pal.Muted, opts.RowBG, 0)
	}
	for i := start; i < end; i++ {
		dot := dots[i]
		dotX := x
		bg := pal.DotBlockBg(dot.Status, dot.Color)
		if i == opts.FocusIdx {
			bg = pal.Focus
		}
		gap := " "
		s.beginComposite()
		if opts.Style == domain.DotStyleLabels {
			label := runewidth.Truncate(dot.Label, 20, "…")
			if i == opts.FocusIdx {
				draw(" ● "+label+" ", pal.Bg, bg, vt.AttrBold)
			} else {
				draw("● ", bg, opts.RowBG, 0)
				draw(label, pal.TextDim, opts.RowBG, 0)
				gap = "  "
			}
		} else {
			draw(" "+string(DotGlyphRune(dot.Glyph))+" ", pal.Bg, bg, vt.AttrBold)
		}
		dotW := x - dotX
		if i+1 < end {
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
	parts := strings.Split(dot.Kind, "_")
	for i, part := range parts {
		r := []rune(part)
		if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
			parts[i] = string(r)
		}
	}
	right := x + maxW
	x = s.DrawText(x, y, right-x, "↳ ", pal.Muted, rowBG, 0)
	x = s.DrawBadge(x, y, right, strings.Join(parts, " "), pal.Bg, pal.DotBlockBg(dot.Status, dot.Color), true)
	x = s.DrawText(x, y, right-x, " ", pal.Text, rowBG, 0)
	x = s.DrawTruncated(x, y, right-x, dot.Label, pal.Text, rowBG, vt.AttrBold)
	if dot.Status != "" {
		x = s.DrawText(x, y, right-x, " · "+dot.Status, pal.SemanticColor(dot.Status), rowBG, vt.AttrBold)
	}
	return s.DrawText(x, y, right-x, "   enter open · ; actions · esc clear", pal.Muted, rowBG, 0)
}
