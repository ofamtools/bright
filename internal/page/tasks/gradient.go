package tasks

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	gradientSpeedFrame   = "frame"
	gradientSpeedHalfSec = "half_sec"
	gradientFrameStep    = 33 * time.Millisecond
	gradientHalfSecStep  = 500 * time.Millisecond
)

// gradientColors is a fixed repeating 40-color cyclic RGB gradient palette.
// Every active task computes color_index = (frame_index + column) % 40 so all
// tasks with a running agent share the exact same color at each screen column
// and animate together in unison. None of the 40 entries equals pal.Focus (#FF2E97).
var gradientColors = [40]vt.Color{
	vt.RGB(0x22, 0xD3, 0xEE), // 00 cyan
	vt.RGB(0x2C, 0xC8, 0xF2), // 01
	vt.RGB(0x38, 0xBD, 0xF8), // 02 sky
	vt.RGB(0x4A, 0xB0, 0xFA), // 03
	vt.RGB(0x5B, 0xA2, 0xFA), // 04
	vt.RGB(0x6D, 0x94, 0xFA), // 05
	vt.RGB(0x7E, 0x87, 0xFA), // 06 indigo
	vt.RGB(0x90, 0x7C, 0xFA), // 07
	vt.RGB(0xA2, 0x74, 0xFA), // 08 violet
	vt.RGB(0xB3, 0x6E, 0xF7), // 09
	vt.RGB(0xC2, 0x6B, 0xEC), // 10 orchid
	vt.RGB(0xD0, 0x6A, 0xDC), // 11
	vt.RGB(0xDC, 0x6B, 0xC8), // 12
	vt.RGB(0xE6, 0x6E, 0xB2), // 13
	vt.RGB(0xEE, 0x73, 0x9B), // 14 rose-coral
	vt.RGB(0xF4, 0x7A, 0x84), // 15
	vt.RGB(0xF8, 0x84, 0x6E), // 16 coral
	vt.RGB(0xFA, 0x90, 0x5B), // 17
	vt.RGB(0xFB, 0x9D, 0x4A), // 18 orange
	vt.RGB(0xFB, 0xAA, 0x3D), // 19
	vt.RGB(0xFA, 0xB8, 0x35), // 20 amber
	vt.RGB(0xF7, 0xC5, 0x34), // 21
	vt.RGB(0xF2, 0xD1, 0x3A), // 22 gold
	vt.RGB(0xE6, 0xDB, 0x45), // 23
	vt.RGB(0xD4, 0xE2, 0x53), // 24
	vt.RGB(0xBD, 0xE6, 0x64), // 25 lime-mint
	vt.RGB(0xA3, 0xE8, 0x76), // 26
	vt.RGB(0x88, 0xE8, 0x8A), // 27
	vt.RGB(0x6D, 0xE7, 0x9E), // 28 mint
	vt.RGB(0x55, 0xE4, 0xB0), // 29
	vt.RGB(0x41, 0xE0, 0xC1), // 30 teal-mint
	vt.RGB(0x32, 0xDC, 0xCF), // 31
	vt.RGB(0x28, 0xD8, 0xDA), // 32
	vt.RGB(0x22, 0xD5, 0xE2), // 33
	vt.RGB(0x20, 0xD4, 0xE8), // 34
	vt.RGB(0x20, 0xD4, 0xEC), // 35
	vt.RGB(0x21, 0xD4, 0xEE), // 36
	vt.RGB(0x21, 0xD3, 0xEE), // 37
	vt.RGB(0x22, 0xD3, 0xEE), // 38
	vt.RGB(0x22, 0xD3, 0xEE), // 39 wraps smoothly to 00
}

// tasksRunningGradientEnabled reports whether active-agent tasks render with the
// synchronized 40-color gradient animation (opt-out via `ui.tasks_running_gradient`).
func tasksRunningGradientEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_running_gradient", true)
}

// tasksGradientSpeed returns "frame" (autoincrement every render frame) or "half_sec"
// (advance once every 0.5s).
func tasksGradientSpeed(s page.Snapshot) string {
	if strings.EqualFold(strings.TrimSpace(settingText(s, "ui.tasks_gradient_speed")), gradientSpeedHalfSec) {
		return gradientSpeedHalfSec
	}
	return gradientSpeedFrame
}

// gradientColorAt computes color_index = (frame_index + column) % 40 and guards against
// colliding with pal.Focus / pal.FocusBg on custom themes.
func gradientColorAt(frameIndex, column int, pal render.Palette) vt.Color {
	n := len(gradientColors)
	idx := (frameIndex + column) % n
	if idx < 0 {
		idx += n
	}
	col := gradientColors[idx]
	if col == pal.Focus || col == pal.FocusBg {
		return nonFocusGutterColor(col, pal)
	}
	return col
}

// gradientAnim holds the private animation clock and frame counter for synchronized
// running-agent task text on the Tasks page. Strictly encapsulated.
type gradientAnim struct {
	frame    int
	lastStep time.Time
	wake     time.Time
	active   bool
}

func (g *gradientAnim) step(now time.Time, enabled bool, speed string, anyRunning bool) {
	if !enabled || !anyRunning {
		g.active = false
		g.wake = time.Time{}
		return
	}
	g.active = true
	if now.IsZero() {
		g.frame = (g.frame + 1) % len(gradientColors)
		g.wake = time.Time{}
		return
	}
	if speed == gradientSpeedHalfSec {
		if g.lastStep.IsZero() {
			g.lastStep = now
		} else if elapsed := now.Sub(g.lastStep); elapsed >= gradientHalfSecStep {
			steps := int(elapsed / gradientHalfSecStep)
			g.frame = (g.frame + steps) % len(gradientColors)
			g.lastStep = g.lastStep.Add(time.Duration(steps) * gradientHalfSecStep)
		}
		g.wake = g.lastStep.Add(gradientHalfSecStep)
		return
	}
	// Frame mode: autoincrement every frame tick.
	if g.lastStep.IsZero() {
		g.lastStep = now
	} else {
		g.frame = (g.frame + 1) % len(gradientColors)
		g.lastStep = now
	}
	g.wake = now.Add(gradientFrameStep)
}

func (g *gradientAnim) frameIndex() int {
	return g.frame
}

// painter draws the text between the pills of a title in the gradient.
func (g *gradientAnim) painter(scr *render.Screen, bg vt.Color, attrs vt.Attr, pal render.Palette) func(x, y, w int, text string) int {
	return func(x, y, w int, text string) int {
		return drawGradientText(scr, x, y, w, text, bg, attrs, g.frame, false, pal)
	}
}

func (g *gradientAnim) wakeAt() time.Time {
	if !g.active {
		return time.Time{}
	}
	return g.wake
}

// isRunningGradientPane reports whether pane is an agent at work. A shell is not an agent,
// whatever command runs in it.
func isRunningGradientPane(pane domain.Record) bool {
	if !isLiveCmdPane(pane) || domain.IsShellHarness(pane.StringProp("harness")) {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(pane.StringProp("runStatus")))
	switch st {
	case "running", "working", "active", "in_progress", "streaming", "thinking", "needs_input":
		return true
	}
	return false
}

// buildRunningPaneTasks indexes task IDs that have at least one live running agent pane.
func buildRunningPaneTasks(groups map[string]hubGroups) map[string]bool {
	out := map[string]bool{}
	for taskID, g := range groups {
		for _, pane := range g[1] {
			if isRunningGradientPane(pane) {
				out[taskID] = true
				break
			}
		}
	}
	return out
}

// drawGradientText paints text at (x, y) within maxWidth cells using the exact screen-column
// formula color_index = (frameIndex + col) % 40 so all running tasks animate in unison.
func drawGradientText(scr *render.Screen, x, y, maxWidth int, text string, bg vt.Color, attrs vt.Attr, frameIndex int, truncate bool, pal render.Palette) int {
	if maxWidth <= 0 || text == "" {
		return x
	}
	if truncate && runewidth.StringWidth(text) > maxWidth {
		if maxWidth == 1 {
			fg := gradientColorAt(frameIndex, x, pal)
			scr.SetCell(x, y, vt.Cell{Rune: '…', FG: fg, BG: bg, Attrs: attrs, Width: 1})
			return x + 1
		}
		text = runewidth.Truncate(text, maxWidth-1, "") + "…"
	}
	cx := x
	limit := x + maxWidth
	for _, r := range text {
		if r == '\n' || r == '\r' {
			break
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			continue
		}
		if cx+rw > limit {
			break
		}
		fg := gradientColorAt(frameIndex, cx, pal)
		scr.SetCell(cx, y, vt.Cell{Rune: r, FG: fg, BG: bg, Attrs: attrs, Width: uint8(rw)})
		if rw == 2 && cx+1 < limit {
			scr.SetCell(cx+1, y, vt.Cell{Rune: 0, FG: fg, BG: bg, Attrs: attrs, Width: 0})
		}
		cx += rw
	}
	return cx
}
