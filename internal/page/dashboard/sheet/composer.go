package sheet

import (
	"cmp"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/codeform"
	"ofam.dev/o-tui/pill"
	"ofam.dev/o-tui/screen"
)

// ZoneComposer is the clickable hit zone covering the centered Dashboard Omni-Composer.
const (
	ZoneComposer    = "dash_composer"
	ZoneCodedOption = codeform.HitKindOption
	ZoneCodedMode   = codeform.HitKindMode
	ZoneCodedPrefix = codeform.HitKindPrefix
)

const (
	composerMinWidth      = 48
	composerNarrowCutoff  = 52
	defaultComposerLines  = 4
	composerMinLines      = 1
	composerMaxLines      = 12
	composerPlaceholder   = "Ask #ask:medium, configure #config, dispatch #agent, reply #re:agent, queue #queue:ready, or /tasks /profiles /new..."
	composerDefaultHeader = "Ready · #config #ask #agent #re: #queue:ready · /tasks /profiles /usage /unread /new"
)

func (v View) codedFormActive() bool {
	return v.ShowComposer && v.CodedFormsEnabled && v.CodedSession != nil
}

func (v View) composerBodyLines() int {
	if v.codedFormActive() {
		return 1 // Single-line coded input when a coded form drawer is active below.
	}
	if v.ComposerLines > 0 {
		return max(composerMinLines, min(v.ComposerLines, composerMaxLines))
	}
	return defaultComposerLines
}

func (v View) codedGridHeight(boxW int) int {
	if !v.codedFormActive() || boxW < 12 {
		return 0
	}
	return codeform.Height(boxW, v.CodedSession, codeform.DrawStyle{
		MinCardW:   22,
		MaxCols:    4,
		ShowFooter: true,
	}, screen.DefaultPalette())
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

// composerRows is the vertical height reserved for the Omni-Composer (plus its inline coded-form
// keycap card grid when active) above the card grid gap, or 0 when opted out.
func (v View) composerRows() int {
	if !v.ShowComposer {
		return 0
	}
	box := v.composerBox(v.sheetArea().W)
	if box.H == 0 {
		return 0
	}
	return box.H + v.codedGridHeight(box.W)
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
	gridH := v.codedGridHeight(rel.W)
	totalH := rel.H + gridH
	if rel.Y+totalH <= v.Scroll || rel.Y >= v.Scroll+d.view.H {
		return
	}

	focused := d.live && v.OnComposer
	editing := focused && v.ComposerEditing
	codedActive := v.codedFormActive()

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
	// on the left, plus INSERT / USE / EDIT badge pill on the right while editing.
	headerY := r.Y
	left, right := r.X+2, r.X+r.W-2
	hdrRight := right
	if codedActive {
		modeBadge := board.Pill{Text: "USE", Tone: "emerald"}
		if v.CodedSession.Mode() == codeform.SessionEdit {
			modeBadge = board.Pill{Text: "EDIT CODES", Tone: "amber"}
		}
		pw := textWidth(modeBadge.Text) + 2
		if hdrRight-pw > left+12 {
			d.statusBadge(hdrRight-pw, headerY, hdrRight, modeBadge)
			hdrRight -= pw + 1
		}
	} else if editing {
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

	// Multi-line wrapped textarea (1-4 lines; 1 line while coded form drawer is active) with caret when editing.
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

	// In single-line coded form mode, show live resolved pills on the right side of the single line.
	textW := innerW
	if codedActive {
		if sy, ok := d.at(bodyTop); ok {
			sumPills := codeform.SummaryPills(v.CodedSession.Result(), false)
			if len(sumPills) > 0 && innerW > 28 {
				st := pill.Style{Variant: pill.VariantInline, Gap: 1, RowBG: d.bg, AllowTruncate: true}
				pw, _, _, _ := pill.MeasureStrip(sumPills, innerW/2, st, pill.StripOptions{})
				if pw > 0 && innerW-pw-2 >= 14 {
					textW = innerW - pw - 2
					pill.DrawStrip(d.scr.Core(), left+2+textW+2, sy, pw, sumPills, st, pill.StripOptions{}, d.pal)
				}
			}
		}
	}

	lines, curLine, curCol := wrapComposerLines(v.ComposerText, v.ComposerCursor, textW)
	startLine := 0
	if curLine >= bodyH {
		startLine = curLine - bodyH + 1
	}
	if startLine+bodyH > len(lines) {
		startLine = max(0, len(lines)-bodyH)
	}
	for i := 0; i < bodyH && startLine+i < len(lines); i++ {
		y := bodyTop + i
		d.link(left+2, y, textW, lines[startLine+i], d.pal.Text, 0, zone)
	}
	if editing && (!codedActive || v.CodedSession.Mode() == codeform.SessionUse) {
		visLine := curLine - startLine
		if visLine >= 0 && visLine < bodyH {
			if sy, ok := d.at(bodyTop + visLine); ok {
				cx := min(left+2+curCol, left+2+textW)
				d.scr.SetCursor(cx, sy, true)
			}
		}
	}

	// Render the multi-column bordered keycap card grid directly below the 1-line input.
	if codedActive && gridH > 0 {
		gridTop := rel.Y + rel.H
		if sy, ok := d.at(gridTop); ok {
			availH := (d.view.Y + d.view.H) - sy
			if availH >= 3 {
				footerHint := "Type option letters in any order or click any pill"
				if v.CodedSession.Mode() == codeform.SessionEdit {
					footerHint = "Select an option pill and type a new letter to rebind"
				}
				codeform.Draw(d.scr.Core(), screen.Rect{
					X: d.view.X + rel.X,
					Y: sy,
					W: rel.W,
					H: min(gridH, availH),
				}, v.CodedSession, codeform.DrawStyle{
					Scope:       "page",
					MinCardW:    22,
					MaxCols:     4,
					ShowFooter:  true,
					FooterHint:  footerHint,
					Background:  d.pal.Bg,
					CardBG:      d.pal.Surface,
					FocusedLive: focused,
				}, d.pal)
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
