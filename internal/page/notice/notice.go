// Package notice renders reusable top flash banners for forms, dropdowns, and pickers.
package notice

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Tone names supported by flash notices.
const (
	ToneRose  = "rose"
	ToneAmber = "amber"
	ToneCyan  = "cyan"
)

// Text formats msg with a tone-matched icon prefix, or returns "" when empty.
func Text(msg, tone string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	switch tone {
	case ToneRose:
		return " ⚠ " + msg + " "
	case ToneCyan:
		return " ◈ " + msg + " "
	default:
		return " ✦ " + msg + " "
	}
}

// Height reports how many terminal rows a notice banner occupies (0 or 1).
func Height(msg string) int {
	if strings.TrimSpace(msg) != "" {
		return 1
	}
	return 0
}

// Draw paints a 1-row high-contrast flash banner at (x, y) and returns the next Y coordinate.
func Draw(sc *render.Screen, x, y, w int, msg, tone string, pal render.Palette) int {
	label := Text(msg, tone)
	if label == "" || w <= 0 {
		return y
	}
	bg := pal.Amber
	switch tone {
	case ToneRose:
		bg = pal.Rose
	case ToneCyan:
		bg = pal.Cyan
	}
	sc.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Bg, bg, vt.AttrBold)
	sc.DrawTruncated(x, y, w, label, pal.Bg, bg, vt.AttrBold)
	return y + 1
}
