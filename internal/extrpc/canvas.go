package extrpc

import (
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/views"
)

// PaintCanvasOps renders pure-data JSON views.CanvasOps onto screen clipped to area.
func PaintCanvasOps(screen *render.Screen, area render.Rect, ops views.CanvasOps, pal render.Palette, bg vt.Color, panX, panY int, focusedID string) {
	if screen == nil || area.W <= 0 || area.H <= 0 {
		return
	}
	for _, ln := range ops.Lines {
		drawConnector(screen, area, ln.X1-panX, ln.Y1-panY, ln.X2-panX, ln.Y2-panY, toneColor(pal, ln.Style.Tone, pal.Muted), bg)
	}
	for _, m := range ops.Marks {
		mx, my, text := m.X-panX, m.Y-panY, m.Run.Text
		if text == "" || my < 0 || my >= area.H || mx >= area.W {
			continue
		}
		drawX, maxW := area.X+mx, area.W-mx
		if mx < 0 {
			rs := []rune(text)
			if -mx >= len(rs) {
				continue
			}
			text, drawX, maxW = string(rs[-mx:]), area.X, area.W
		}
		fg, cellBG, attrs := toneColor(pal, m.Run.Style.Tone, pal.Text), bg, vt.Attr(m.Run.Style.Attrs())
		if focusedID != "" && m.Target.Ref.ID == focusedID {
			fg, cellBG, attrs = pal.Focus, pal.FocusBg, attrs|vt.AttrBold
		}
		screen.DrawTruncated(drawX, area.Y+my, maxW, text, fg, cellBG, attrs)
	}
}

func toneColor(pal render.Palette, tone string, fallback vt.Color) vt.Color {
	if c, ok := map[string]vt.Color{"": fallback, "text": pal.Text, "dim": pal.TextDim, "muted": pal.TextDim, "accent": pal.Accent, "focus": pal.Focus, "bg": pal.Bg}[tone]; ok {
		return c
	}
	return pal.SemanticColor(tone)
}

func drawConnector(s *render.Screen, area render.Rect, x1, y1, x2, y2 int, fg, bg vt.Color) {
	put := func(gx, gy int, ch string) {
		if gx >= 0 && gx < area.W && gy >= 0 && gy < area.H {
			s.DrawText(area.X+gx, area.Y+gy, 1, ch, fg, bg, 0)
		}
	}
	dir := func(a, b int) int { return map[bool]int{true: -1, false: 1}[b < a] }
	midY := (y1 + y2) / 2
	for cy := y1; cy != midY; cy += dir(y1, midY) {
		put(x1, cy, "│")
	}
	for cx := x1; cx != x2; cx += dir(x1, x2) {
		put(cx, midY, "─")
	}
	for cy := midY; cy != y2; cy += dir(midY, y2) {
		put(x2, cy, "│")
	}
	put(x2, y2, map[bool]string{true: "▼", false: map[bool]string{true: "▶", false: "●"}[x2 > x1]}[y2 > y1])
}
