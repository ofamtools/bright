// Package notice renders reusable top flash banners for forms, dropdowns, and pickers.
package notice

import (
	"ofam.dev/mabuchii/internal/render"
	onotice "ofam.dev/o-tui/notice"
)

// Tone names supported by flash notices.
const (
	ToneRose    = onotice.ToneRose
	ToneAmber   = onotice.ToneAmber
	ToneCyan    = onotice.ToneCyan
	ToneEmerald = onotice.ToneEmerald
)

// Text formats msg with a tone-matched icon prefix, or returns "" when empty.
func Text(msg, tone string) string { return onotice.Text(msg, tone) }

// Height reports how many terminal rows a notice banner occupies (0 or 1).
func Height(msg string) int { return onotice.Height(msg) }

// Draw paints a 1-row high-contrast flash banner at (x, y) and returns the next Y coordinate.
func Draw(sc *render.Screen, x, y, w int, msg, tone string, pal render.Palette) int {
	if sc == nil {
		return y
	}
	return onotice.Draw(sc.Core(), x, y, w, msg, tone, pal)
}
