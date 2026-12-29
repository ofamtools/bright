package replay

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	defaultDotScrollMargin = 3
	dotGhostRune           = '◌'
	dotGhostSlotWidth      = 2 // constant left/right overflow reserve so real dots never jitter
)

// dotStepper tracks the focused step index and horizontal viewport window of the
// single-character glyph dot strip. Focus can never land on a dimmed ghost dot.
type dotStepper struct {
	focus   int
	offset  int
	lastVis int
}

func (d dotStepper) focusIdx() int  { return d.focus }
func (d dotStepper) offsetIdx() int { return d.offset }
func (d dotStepper) visible() int   { return d.lastVis }

func (d *dotStepper) reset() {
	d.focus = 0
	d.offset = 0
}

// step moves focus by delta and updates offset according to the scroll-off margin rule.
func (d *dotStepper) step(delta, n, vis, margin int) {
	if n <= 0 {
		d.focus, d.offset = 0, 0
		return
	}
	d.focus = clampInt(d.focus+delta, 0, n-1)
	d.reconcile(n, vis, margin)
}

// jump moves focus directly to target and updates offset according to the scroll-off margin rule.
func (d *dotStepper) jump(target, n, vis, margin int) {
	if n <= 0 {
		d.focus, d.offset = 0, 0
		return
	}
	d.focus = clampInt(target, 0, n-1)
	d.reconcile(n, vis, margin)
}

// reconcile clamps focus and shifts offset only when focus enters the scroll-off margin
// near an edge that still has hidden overflow dots.
func (d *dotStepper) reconcile(n, vis, margin int) {
	if n <= 0 {
		d.focus = 0
		d.offset = 0
		d.lastVis = 0
		return
	}
	d.focus = clampInt(d.focus, 0, n-1)
	if vis <= 0 {
		vis = n
	}
	if vis > n {
		vis = n
	}
	d.lastVis = vis
	if vis >= n {
		d.offset = 0
		return
	}
	maxOffset := n - vis
	d.offset = clampInt(d.offset, 0, maxOffset)

	m := max(0, margin)
	half := max(0, (vis-1)/2)
	if m > half {
		m = half
	}

	// Stepping right: while right overflow exists, hold offset until fewer than m visible
	// dots remain ahead of focus, then advance offset to keep m visible dots ahead until
	// right overflow is exhausted.
	if d.offset+vis < n && (d.offset+vis-1)-d.focus < m {
		d.offset = min(maxOffset, d.focus+m-vis+1)
	}
	// Stepping left: symmetrically, while left overflow exists, hold offset until fewer
	// than m visible dots remain behind focus, then decrease offset to keep m dots behind.
	if d.offset > 0 && d.focus-d.offset < m {
		d.offset = max(0, d.focus-m)
	}

	// Guarantee focus stays strictly inside the visible real dot window.
	if d.focus < d.offset {
		d.offset = d.focus
	} else if d.focus >= d.offset+vis {
		d.offset = min(maxOffset, d.focus-vis+1)
	}
}

// hasLeftOverflow reports whether hidden dots exist to the left of the visible window.
func (d dotStepper) hasLeftOverflow() bool { return d.offset > 0 }

// hasRightOverflow reports whether hidden dots exist to the right of the visible window.
func (d dotStepper) hasRightOverflow(n, vis int) bool {
	if n <= 0 || vis <= 0 {
		return false
	}
	return d.offset+vis < n
}

// maxVisibleDots computes how many 1-char real dots (separated by 1 space) fit inside
// availW cells while reserving constant 2-cell left and right ghost overflow slots.
func maxVisibleDots(availW, n int) int {
	if n <= 0 || availW <= 0 {
		return 0
	}
	inner := availW - 2*dotGhostSlotWidth
	if inner < 1 {
		return min(n, max(1, (availW+1)/2))
	}
	return min(n, (inner+1)/2)
}

// dotScrollMargin reads the configurable scroll-off margin from setting
// "ui.dot_scroll_margin" (default 3, clamped >= 0).
func dotScrollMargin(s page.Snapshot) int {
	if s == nil {
		return defaultDotScrollMargin
	}
	for rec := range s.Records("setting") {
		if rec.ID != "ui.dot_scroll_margin" {
			continue
		}
		raw, ok := rec.Prop("value")
		if !ok || raw == nil {
			return defaultDotScrollMargin
		}
		switch v := raw.(type) {
		case int:
			return max(0, v)
		case int64:
			return max(0, int(v))
		case float64:
			return max(0, int(v))
		case string:
			parsed, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return defaultDotScrollMargin
			}
			return max(0, parsed)
		default:
			parsed, err := strconv.Atoi(strings.TrimSpace(rec.StringProp("value")))
			if err != nil {
				return defaultDotScrollMargin
			}
			return max(0, parsed)
		}
	}
	return defaultDotScrollMargin
}

// dotGlyphAndColor returns the 1-char status glyph and semantic color for an unfocused dot.
// Unfocused dots NEVER return pal.Focus or pal.FocusBg.
func dotGlyphAndColor(step replayStep, pal render.Palette) (rune, vt.Color) {
	var r rune
	var fg vt.Color
	switch step.effectiveStatus() {
	case statusRunning:
		r, fg = '●', pal.Cyan
	case statusDone:
		r, fg = '✓', pal.Emerald
	case statusNeedsInput:
		r, fg = '?', pal.Amber
	case statusError:
		r, fg = '✗', pal.Rose
	case statusSkipped:
		r, fg = '·', pal.TextDim
	default:
		r, fg = '○', pal.Muted
	}
	if fg == pal.Focus || fg == pal.FocusBg {
		fg = pal.TextDim
		if fg == pal.Focus || fg == pal.FocusBg {
			fg = pal.Muted
		}
	}
	return r, fg
}

// drawStrip renders the centered 1-char glyph dot strip inside [x, x+availW) at row y.
// Constant 2-cell left and right overflow slots prevent horizontal jitter when dimmed
// ghost dots appear or disappear.
func (d dotStepper) drawStrip(screen *render.Screen, x, y, availW int, steps []replayStep, pal render.Palette, rowBG vt.Color) {
	n := len(steps)
	if n == 0 || availW < 1 {
		return
	}
	vis := maxVisibleDots(availW, n)
	if vis <= 0 {
		return
	}
	start := clampInt(d.offset, 0, max(0, n-vis))
	end := min(n, start+vis)

	reserveGhosts := availW >= 2*dotGhostSlotWidth+1
	dotsW := 2*(end-start) - 1
	totalW := dotsW
	if reserveGhosts {
		totalW += 2 * dotGhostSlotWidth
	}
	cx := x + max(0, (availW-totalW)/2)
	screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: x, Y: y, W: availW, H: 1},
		Scope: "page", Kind: "region", ID: "dots",
	})

	if reserveGhosts {
		if start > 0 {
			screen.SetCell(cx, y, vt.Cell{Rune: dotGhostRune, FG: pal.Muted, BG: rowBG, Attrs: vt.AttrDim, Width: 1})
			screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: cx, Y: y, W: 1, H: 1},
				Scope: "page", Kind: "dot", ID: "step", Index: max(0, start-1),
			})
		} else {
			screen.SetCell(cx, y, vt.Cell{Rune: ' ', FG: pal.Muted, BG: rowBG, Width: 1})
		}
		screen.SetCell(cx+1, y, vt.Cell{Rune: ' ', FG: pal.Muted, BG: rowBG, Width: 1})
		cx += dotGhostSlotWidth
	}

	for i := start; i < end; i++ {
		glyph, fg := dotGlyphAndColor(steps[i], pal)
		if i == d.focus {
			screen.SetCell(cx, y, vt.Cell{Rune: glyph, FG: pal.Bg, BG: pal.Focus, Attrs: vt.AttrBold, Width: 1})
		} else {
			screen.SetCell(cx, y, vt.Cell{Rune: glyph, FG: fg, BG: rowBG, Width: 1})
		}
		screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: cx, Y: y, W: 1, H: 1},
			Scope: "page", Kind: "dot", ID: "step", Index: i,
		})
		cx++
		if i+1 < end {
			screen.SetCell(cx, y, vt.Cell{Rune: ' ', FG: pal.Muted, BG: rowBG, Width: 1})
			cx++
		}
	}

	if reserveGhosts {
		screen.SetCell(cx, y, vt.Cell{Rune: ' ', FG: pal.Muted, BG: rowBG, Width: 1})
		if end < n {
			screen.SetCell(cx+1, y, vt.Cell{Rune: dotGhostRune, FG: pal.Muted, BG: rowBG, Attrs: vt.AttrDim, Width: 1})
			screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: cx + 1, Y: y, W: 1, H: 1},
				Scope: "page", Kind: "dot", ID: "step", Index: min(n-1, end),
			})
		} else {
			screen.SetCell(cx+1, y, vt.Cell{Rune: ' ', FG: pal.Muted, BG: rowBG, Width: 1})
		}
	}
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
