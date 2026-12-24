package render

import (
	"fmt"

	"bright/internal/vt"
)

const (
	// StarGutterWidth is the fixed left gutter on every list row: the star, or a blank,
	// then a space, so content stays aligned.
	StarGutterWidth = 2
	StarGlyph       = "★"
)

// DrawStarGutter draws the gutter and returns the x after it.
func (s *Screen) DrawStarGutter(x, y int, starred bool, bg vt.Color, pal Palette) int {
	if starred {
		s.beginComposite()
		s.DrawText(x, y, 1, StarGlyph, pal.Amber, bg, vt.AttrBold)
		s.DrawText(x+1, y, 1, " ", pal.Text, bg, 0)
		s.endComposite()
		s.recordStarIndicator(Rect{X: x, Y: y, W: 1, H: 1})
	} else {
		s.DrawText(x, y, StarGutterWidth, "  ", pal.Muted, bg, 0)
	}
	return x + StarGutterWidth
}

// StarredText highlights a starred row without using the exclusive Focus colour.
func StarredText(starred bool, baseFG vt.Color, baseAttr vt.Attr, pal Palette) (vt.Color, vt.Attr) {
	if !starred {
		return baseFG, baseAttr
	}
	return pal.Amber, baseAttr | vt.AttrBold
}

// DrawScrollBadge shows a position such as "↑ 12-34/48 ↓" when rows are out of view.
func (s *Screen) DrawScrollBadge(rightX, y, start, rendered, total int, pal Palette, bg vt.Color) {
	if total <= 0 || rendered <= 0 || (start == 0 && start+rendered >= total) {
		return
	}
	up := " "
	if start > 0 {
		up = "↑"
	}
	dn := " "
	if start+rendered < total {
		dn = "↓"
	}
	txt := fmt.Sprintf("%s %d-%d/%d %s", up, start+1, min(start+rendered, total), total, dn)
	x := rightX - len([]rune(txt))
	if x < 0 {
		return
	}
	s.DrawText(x, y, len([]rune(txt))+1, txt, pal.Cyan, bg, vt.AttrBold)
}

// DrawFilterChip draws one choice of a filter row, and returns where the next one starts.
func (s *Screen) DrawFilterChip(x, y, maxX int, label string, active bool, pal Palette) int {
	if active {
		return s.DrawBadge(x, y, maxX, label, pal.Bg, pal.Accent, true) + 1
	}
	return s.DrawBadge(x, y, maxX, label, pal.Muted, pal.Surface, false) + 1
}

// DrawModalPreview draws a separated detail pane at the bottom of a modal.
func (s *Screen) DrawModalPreview(x, y, w, h int, heading string, lines []string, pal Palette) {
	if h < 2 || w < 10 {
		return
	}
	s.DrawHLine(x, y, w, pal.Border, pal.Surface)
	if heading != "" {
		s.DrawTruncated(x+1, y, max(w-2, 4), " "+heading+" ", pal.Blue, pal.Surface, vt.AttrBold)
	}
	avail := h - 1
	for i := 0; i < avail && i < len(lines); i++ {
		fg := pal.TextDim
		var attrs vt.Attr
		if i == 0 {
			fg = pal.Text
			attrs = vt.AttrBold
		}
		line := lines[i]
		if i == avail-1 && len(lines) > avail {
			more := fmt.Sprintf(" (+%d more lines)", len(lines)-avail)
			line = Truncate(line, max(w-len(more), 4)) + more
		}
		s.DrawTruncated(x, y+1+i, w, line, fg, pal.Surface, attrs)
	}
}
