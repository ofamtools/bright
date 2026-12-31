package sheet

import (
	"cmp"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// ZoneComposer is the clickable hit zone covering the centered Dashboard Omni-Composer.
const ZoneComposer = "dash_composer"

const (
	composerMinWidth      = 48
	composerNarrowCutoff  = 52
	defaultComposerLines  = 4
	composerMinLines      = 1
	composerMaxLines      = 12
	composerPlaceholder   = "Ask #ask:medium, dispatch #agent, reply #re:agent, queue #queue:ready, or /tasks /profiles /usage /new..."
	composerDefaultHeader = "Ready · #ask #agent #re: #queue:ready · /tasks /profiles /usage /unread /new"
)

func (v View) composerBodyLines() int {
	if v.ComposerLines > 0 {
		return max(composerMinLines, min(v.ComposerLines, composerMaxLines))
	}
	return defaultComposerLines
}

// composerTop is the sheet Y coordinate where the centered Omni-Composer begins:
// immediately underneath ACTIVE RELEASES & PIPELINES (or the gauges when idle).
func (v View) composerTop() int {
	return v.gaugeRows() + v.activeFlowsRows()
}

// composerBox returns the sheet-relative rect (X relative to sheet left, Y on sheet)
// for the centered Hero Omni-Composer (~72% width centered, min 48 cols, full width on narrow screens).
func (v View) composerBox(availW int) render.Rect {
	if !v.ShowComposer || availW <= 0 {
		return render.Rect{}
	}
	var boxW, boxX int
	if availW <= composerNarrowCutoff {
		boxW = availW
		boxX = 0
	} else {
		boxW = max(composerMinWidth, min(availW-4, availW*72/100))
		boxW = min(boxW, availW)
		boxX = (availW - boxW) / 2
	}
	bodyH := v.composerBodyLines()
	return render.Rect{
		X: boxX,
		Y: v.composerTop(),
		W: boxW,
		H: bodyH + 2, // top border with embedded route micro-header + body lines + bottom border
	}
}

// composerRows is the vertical height reserved for the Omni-Composer above the card grid gap,
// or 0 when opted out.
func (v View) composerRows() int {
	if !v.ShowComposer {
		return 0
	}
	return v.composerBox(v.sheetArea().W).H
}

// ComposerRect exposes the laid-out sheet-relative composer rect for layout verification.
func (v View) ComposerRect() render.Rect {
	return v.composerBox(v.sheetArea().W)
}

// ComposerScreenRect returns the rendered screen-space rectangle of the centered Omni-Composer box
// given the sheet's rendered viewport area on screen, or an empty rect if hidden or scrolled out.
func (v View) ComposerScreenRect(sheetArea render.Rect) render.Rect {
	if !v.ShowComposer || sheetArea.W <= 0 || sheetArea.H <= 0 {
		return render.Rect{}
	}
	rel := v.composerBox(sheetArea.W)
	if rel.W < 10 || rel.H < 3 {
		return render.Rect{}
	}
	if rel.Y+rel.H <= v.Scroll || rel.Y >= v.Scroll+sheetArea.H {
		return render.Rect{}
	}
	return render.Rect{
		X: sheetArea.X + rel.X,
		Y: sheetArea.Y + rel.Y - v.Scroll,
		W: rel.W,
		H: rel.H,
	}
}

func (d painter) drawComposer(v View) {
	if !v.ShowComposer {
		return
	}
	rel := v.composerBox(d.view.W)
	if rel.W < 10 || rel.H < 3 {
		return
	}
	if rel.Y+rel.H <= v.Scroll || rel.Y >= v.Scroll+d.view.H {
		return
	}

	focused := d.live && v.OnComposer
	editing := focused && v.ComposerEditing

	d.bg = d.pal.Surface
	if editing {
		d.bg = d.pal.SurfaceHi
	}
	border := d.pal.Border
	if focused {
		border = d.pal.Focus
	}

	r := render.Rect{X: d.view.X + rel.X, Y: rel.Y, W: rel.W, H: rel.H}
	d.box(r, border, ZoneComposer, "composer", 0)

	zone := render.HitZone{Kind: ZoneComposer, ID: "composer"}
	for row := r.Y + 1; row < r.Y+r.H-1; row++ {
		d.link(r.X+1, row, r.W-2, strings.Repeat(" ", max(0, r.W-2)), d.pal.Text, 0, zone)
	}

	// Crisp top micro-header embedded into the top border: live deterministic route blueprint
	// on the left, plus INSERT badge pill on the right while editing.
	headerY := r.Y
	left, right := r.X+2, r.X+r.W-2
	hdrRight := right
	if editing {
		badge := board.Pill{Text: "INSERT", Tone: "emerald"}
		pw := textWidth(badge.Text) + 2
		if hdrRight-pw > left+12 {
			d.statusBadge(hdrRight-pw, headerY, hdrRight, badge)
			hdrRight -= pw + 1
		}
	}

	routeText := cmp.Or(strings.TrimSpace(v.ComposerRoute), composerDefaultHeader)
	routeTone := cmp.Or(strings.TrimSpace(v.ComposerTone), "muted")
	if strings.TrimSpace(v.ComposerText) != "" {
		d.pill(left, headerY, hdrRight, board.Pill{Text: routeText, Tone: routeTone})
	} else {
		glyphTone := d.color("teal")
		if focused {
			glyphTone = d.pal.Focus
		}
		x := d.text(left, headerY, 3, " ✦ ", glyphTone, vt.AttrBold)
		label := routeText + " "
		d.text(x, headerY, max(0, hdrRight-x), label, d.pal.Muted, 0)
	}

	// Multi-line wrapped textarea (1-4 lines) with caret when editing.
	innerW := max(4, right-left-2)
	bodyTop := r.Y + 1
	bodyH := r.H - 2

	promptGlyphTone := d.pal.Muted
	if editing {
		promptGlyphTone = d.color("emerald")
	} else if focused {
		promptGlyphTone = d.pal.Focus
	}
	d.text(left, bodyTop, 2, "› ", promptGlyphTone, vt.AttrBold)

	if v.ComposerText == "" {
		d.link(left+2, bodyTop, innerW, composerPlaceholder, d.pal.Muted, vt.AttrItalic, zone)
		if editing {
			if sy, ok := d.at(bodyTop); ok {
				d.scr.SetCursor(left+2, sy, true)
			}
		}
		return
	}

	lines, curLine, curCol := wrapComposerLines(v.ComposerText, v.ComposerCursor, innerW)
	startLine := 0
	if curLine >= bodyH {
		startLine = curLine - bodyH + 1
	}
	if startLine+bodyH > len(lines) {
		startLine = max(0, len(lines)-bodyH)
	}
	for i := 0; i < bodyH && startLine+i < len(lines); i++ {
		y := bodyTop + i
		d.link(left+2, y, innerW, lines[startLine+i], d.pal.Text, 0, zone)
	}
	if editing {
		visLine := curLine - startLine
		if visLine >= 0 && visLine < bodyH {
			if sy, ok := d.at(bodyTop + visLine); ok {
				cx := min(left+2+curCol, right-1)
				d.scr.SetCursor(cx, sy, true)
			}
		}
	}
}

// wrapComposerLines soft-wraps text into display lines of at most maxW terminal columns
// and computes the visual line and column of rune offset cursor.
func wrapComposerLines(text string, cursor, maxW int) (lines []string, curLine, curCol int) {
	if maxW <= 0 {
		maxW = 1
	}
	runes := []rune(text)
	cursor = max(0, min(cursor, len(runes)))

	var cur strings.Builder
	col := 0
	lineIdx := 0
	placed := false

	for i, r := range runes {
		if i == cursor {
			curLine, curCol, placed = lineIdx, col, true
		}
		if r == '\n' {
			lines = append(lines, cur.String())
			cur.Reset()
			col = 0
			lineIdx++
			continue
		}
		rw := max(1, runewidth.RuneWidth(r))
		if col+rw > maxW && col > 0 {
			lines = append(lines, cur.String())
			cur.Reset()
			col = 0
			lineIdx++
		}
		cur.WriteRune(r)
		col += rw
	}
	if !placed {
		curLine, curCol = lineIdx, col
	}
	lines = append(lines, cur.String())
	return lines, curLine, curCol
}
