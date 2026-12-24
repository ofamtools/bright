package replay

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// dotStripAvailWidth returns the horizontal cell budget for the centered dot strip in
// player mode. Shared between Do/Settle and Draw so scroll-off math matches rendering.
func dotStripAvailWidth(screenW int) int {
	if screenW <= 0 {
		return 40
	}
	return max(5, screenW-4)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	screen, r, pal := c.Screen, c.Area, c.Palette
	if screen == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	if p.activeMode() == modeEditor {
		p.drawEditor(c)
		return
	}
	p.drawPlayer(c, s)
}

func (p *Page) drawPlayer(c page.Canvas, s page.Snapshot) {
	screen, r, pal := c.Screen, c.Area, c.Palette
	x := r.X + 2
	innerW := max(1, r.W-4)
	footerY := r.Y + r.H - 1

	// Top 2-line header + centered glyph dot strip
	headerH := min(2, r.H)
	screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: headerH}, ' ', pal.Text, pal.Surface, 0)

	hx := screen.DrawBadge(x, r.Y, r.X+r.W-2, "▶ Replay", pal.Bg, pal.Emerald, true) + 1
	if target := p.displayTarget(s); target != "" {
		hx = screen.DrawBadge(hx, r.Y, r.X+r.W-2, target, pal.Bg, pal.Cyan, false) + 1
	}
	if p.autoPlay {
		hx = screen.DrawBadge(hx, r.Y, r.X+r.W-2, "AUTO", pal.Bg, pal.Amber, true) + 1
	}

	// Right-side step counter + focused step status badge
	rightEnd := r.X + r.W - 2
	n := p.session.stepCount()
	focusIdx := p.dots.focusIdx()
	rightLabel := "0/0"
	stepStatus := ""
	if n > 0 {
		rightLabel = fmt.Sprintf("%d/%d", focusIdx+1, n)
		if st, ok := p.session.stepAt(focusIdx); ok {
			stepStatus = st.effectiveStatus()
		}
	}
	statusBadgeW := 0
	if stepStatus != "" {
		statusBadgeW = len([]rune(stepStatus)) + 3
	}
	counterW := len([]rune(rightLabel)) + 1
	rightUsed := statusBadgeW + counterW
	titleW := max(4, rightEnd-hx-rightUsed-1)
	title := p.session.titleText()
	if title == "" {
		title = p.session.shortName()
	}
	if title == "" {
		title = "No file loaded"
	}
	screen.DrawTruncated(hx, r.Y, titleW, title, pal.Text, pal.Surface, vt.AttrBold)

	rx := rightEnd - rightUsed
	if rx > hx {
		screen.DrawText(rx, r.Y, counterW, rightLabel, pal.TextDim, pal.Surface, vt.AttrBold)
		if stepStatus != "" {
			stColor := stepStatusColor(stepStatus, pal)
			screen.DrawBadge(rx+counterW, r.Y, rightEnd, stepStatus, pal.Bg, stColor, true)
		}
	}

	// Line 2: centered 1-char glyph dot strip with constant left/right dimmed ghost slots
	if r.H >= 2 {
		steps := p.session.stepsSnapshot()
		if len(steps) > 0 {
			p.dots.drawStrip(screen, x, r.Y+1, dotStripAvailWidth(r.W), steps, pal, pal.Surface)
		} else {
			screen.DrawTruncated(x, r.Y+1, innerW, "○  No steps loaded — press o for Replay Setup or e to add steps", pal.Muted, pal.Surface, vt.AttrItalic)
		}
	}

	// Body layout: preview panel + terminal/quick-start area
	bodyTop := r.Y + 2
	bodyH := max(0, footerY-bodyTop)
	previewH := 0
	if bodyH >= 12 {
		previewH = clampInt(bodyH/4, 5, 7)
	} else if bodyH >= 6 {
		previewH = 4
	} else if bodyH >= 2 {
		previewH = bodyH
	}

	if previewH > 0 {
		previewRect := render.Rect{X: r.X, Y: bodyTop, W: r.W, H: previewH}
		screen.AddHit(render.HitZone{Rect: previewRect, Scope: "page", Kind: "region", ID: "preview"})
		p.drawPreviewPanel(screen, previewRect, pal)
	}

	termTop := bodyTop + previewH
	termH := max(0, footerY-termTop)
	if termH > 0 {
		if previewH > 0 && termH >= 2 {
			screen.DrawHLine(r.X, termTop, r.W, pal.Border, pal.Bg)
			termTop++
			termH--
		}
		termRect := render.Rect{X: r.X, Y: termTop, W: r.W, H: termH}
		screen.AddHit(render.HitZone{Rect: termRect, Scope: "page", Kind: "region", ID: "term"})
		if p.session.pane() != "" && c.Terminal != nil {
			c.Terminal(page.Terminal{Pane: p.session.pane(), Area: termRect, Focused: true})
		} else {
			p.drawQuickStart(screen, termRect, pal)
		}
	}

	// 1-line footer
	if r.H >= 3 {
		screen.FillRect(render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
		hint := "h/l step · s/enter submit · i attach (ctrl+a d detach) · A auto · e checklist · o setup · v output · w save · P pin"
		screen.DrawTruncated(x, footerY, innerW, hint, pal.Muted, pal.Surface, 0)
	}
}

func (p *Page) drawPreviewPanel(screen *render.Screen, area render.Rect, pal render.Palette) {
	if area.H <= 0 || area.W <= 0 {
		return
	}
	x := area.X + 2
	innerW := max(8, area.W-4)
	screen.DrawHLine(area.X, area.Y, area.W, pal.Border, pal.Bg)

	n := p.session.stepCount()
	idx := p.dots.focusIdx()
	step, ok := p.session.stepAt(idx)
	if !ok {
		if area.H >= 2 {
			screen.DrawTruncated(x, area.Y+1, innerW, "Press o to load a replay file or e to author steps in the Checklist Editor.", pal.Muted, pal.Bg, vt.AttrItalic)
		}
		return
	}

	check := "[x]"
	checkColor := pal.Emerald
	if !step.Enabled() {
		check = "[ ]"
		checkColor = pal.TextDim
	}
	modeTag := "PROMPT"
	modeColor := pal.Violet
	if p.showOutput {
		modeTag = "OUTPUT"
		modeColor = pal.Cyan
	}

	// Header overlaid cleanly on the rule row
	hx := x
	maxX := area.X + area.W - 2
	hx = screen.DrawText(hx, area.Y, maxX-hx, fmt.Sprintf(" #%d/%d ", idx+1, n), pal.Text, pal.Bg, vt.AttrBold)
	hx = screen.DrawText(hx, area.Y, maxX-hx, check+" ", checkColor, pal.Bg, vt.AttrBold)
	if t := strings.TrimSpace(step.Title()); t != "" {
		hx = screen.DrawTruncated(hx, area.Y, max(4, maxX-hx-26), t+" ", pal.TextDim, pal.Bg, 0)
	}
	tmplDisp := strings.ReplaceAll(strings.ReplaceAll(p.session.template(), "\n", "\\n"), "\r", "\\r")
	rightMeta := fmt.Sprintf(" %s · fmt:%s ", modeTag, tmplDisp)
	rx := maxX - len([]rune(rightMeta))
	if rx > hx {
		screen.DrawText(rx, area.Y, maxX-rx, rightMeta, modeColor, pal.Bg, vt.AttrBold)
	}

	bodyLines := area.H - 1
	if bodyLines <= 0 {
		return
	}
	content := step.Prompt()
	emptyMsg := "(empty prompt — press e then enter to edit)"
	if p.showOutput {
		content = step.Output()
		emptyMsg = "(no captured output yet — press s to submit or c to capture)"
	}
	if strings.TrimSpace(content) == "" {
		screen.DrawTruncated(x, area.Y+1, innerW, emptyMsg, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	wrapped := render.Wrap(content, innerW)
	maxScroll := max(0, len(wrapped)-bodyLines)
	start := clampInt(p.previewScroll, 0, maxScroll)
	fg := pal.Text
	if !step.Enabled() && !p.showOutput {
		fg = pal.TextDim
	}
	for i := 0; i < bodyLines && start+i < len(wrapped); i++ {
		screen.DrawTruncated(x, area.Y+1+i, innerW, wrapped[start+i], fg, pal.Bg, 0)
	}
	screen.DrawScrollBadge(maxX, area.Y+1, start, min(bodyLines, len(wrapped)-start), len(wrapped), pal, pal.Bg)
}

func (p *Page) drawQuickStart(screen *render.Screen, area render.Rect, pal render.Palette) {
	if area.H < 3 || area.W < 12 {
		return
	}
	lines := []struct {
		text  string
		fg    vt.Color
		attrs vt.Attr
	}{
		{"▶ Replay Quick Start", pal.Emerald, vt.AttrBold},
		{"Press o to open Replay Setup", pal.Text, vt.AttrBold},
		{"File (optional) · Terminal / Agent · Submit template (" + strings.ReplaceAll(p.session.template(), "\n", "\\n") + ")", pal.TextDim, 0},
	}
	if n := p.session.stepCount(); n > 0 {
		lines = append(lines, struct {
			text  string
			fg    vt.Color
			attrs vt.Attr
		}{fmt.Sprintf("%d steps ready (%d enabled) — select or spawn a terminal with o", n, p.session.enabledCount()), pal.Cyan, 0})
	} else {
		lines = append(lines, struct {
			text  string
			fg    vt.Color
			attrs vt.Attr
		}{"Or press e to author a checklist from scratch", pal.Muted, vt.AttrItalic})
	}

	startY := area.Y + max(0, (area.H-len(lines))/2)
	for i, ln := range lines {
		y := startY + i
		if y >= area.Y+area.H {
			break
		}
		w := len([]rune(ln.text))
		cx := area.X + max(2, (area.W-w)/2)
		screen.DrawTruncated(cx, y, max(4, area.W-4), ln.text, ln.fg, pal.Bg, ln.attrs)
	}
}

func (p *Page) drawEditor(c page.Canvas) {
	screen, r, pal := c.Screen, c.Area, c.Palette
	x := r.X + 2
	innerW := max(1, r.W-4)
	footerY := r.Y + r.H - 1

	// Header
	headerH := min(2, r.H)
	screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: headerH}, ' ', pal.Text, pal.Surface, 0)
	hx := screen.DrawBadge(x, r.Y, r.X+r.W-2, "☑ Checklist", pal.Bg, pal.Accent, true) + 1
	name := p.session.shortName()
	if name == "" {
		name = "Unsaved checklist"
	}
	hx = screen.DrawTruncated(hx, r.Y, max(8, r.X+r.W-hx-26), name, pal.Text, pal.Surface, vt.AttrBold) + 1
	if p.session.isDirty() {
		hx = screen.DrawBadge(hx, r.Y, r.X+r.W-2, "modified", pal.Bg, pal.Amber, true) + 1
	}
	summary := fmt.Sprintf("%d/%d enabled", p.session.enabledCount(), p.session.stepCount())
	sx := r.X + r.W - 2 - len([]rune(summary))
	if sx > hx {
		screen.DrawText(sx, r.Y, len([]rune(summary))+1, summary, pal.TextDim, pal.Surface, 0)
	}
	if r.H >= 2 {
		meta := p.session.sourceFile()
		if meta == "" {
			meta = "Press n to add a prompt · w to save snapshot · e to return to Replay Player"
		}
		screen.DrawTruncated(x, r.Y+1, innerW, meta, pal.Muted, pal.Surface, 0)
	}

	bodyTop := r.Y + 2
	bodyH := max(0, footerY-bodyTop)
	if bodyH > 0 {
		if r.W >= 90 {
			leftW := (r.W * 55) / 100
			rightX := r.X + leftW + 1
			rightW := max(0, r.W-leftW-1)
			leftRect := render.Rect{X: r.X, Y: bodyTop, W: leftW, H: bodyH}
			rightRect := render.Rect{X: rightX, Y: bodyTop, W: rightW, H: bodyH}
			screen.AddHit(render.HitZone{Rect: leftRect, Scope: "page", Kind: "region", ID: "list"})
			screen.AddHit(render.HitZone{Rect: rightRect, Scope: "page", Kind: "region", ID: "detail"})
			p.drawChecklistRows(screen, leftRect, pal)
			screen.DrawVLine(r.X+leftW, bodyTop, bodyH, pal.Border, pal.Bg)
			p.drawEditorDetail(screen, rightRect, pal)
		} else {
			listH := max(3, (bodyH*3)/5)
			if listH > bodyH {
				listH = bodyH
			}
			listRect := render.Rect{X: r.X, Y: bodyTop, W: r.W, H: listH}
			screen.AddHit(render.HitZone{Rect: listRect, Scope: "page", Kind: "region", ID: "list"})
			p.drawChecklistRows(screen, listRect, pal)
			detailTop := bodyTop + listH
			detailH := max(0, footerY-detailTop)
			if detailH >= 2 {
				screen.DrawHLine(r.X, detailTop, r.W, pal.Border, pal.Bg)
				detailRect := render.Rect{X: r.X, Y: detailTop + 1, W: r.W, H: detailH - 1}
				screen.AddHit(render.HitZone{Rect: detailRect, Scope: "page", Kind: "region", ID: "detail"})
				p.drawEditorDetail(screen, detailRect, pal)
			}
		}
	}

	// Footer
	if r.H >= 3 {
		screen.FillRect(render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
		hint := "j/k move · space toggle · enter tweak prompt · n add · d del · J/K reorder · w save · e back to player"
		screen.DrawTruncated(x, footerY, innerW, hint, pal.Muted, pal.Surface, 0)
	}
}

func (p *Page) drawChecklistRows(screen *render.Screen, area render.Rect, pal render.Palette) {
	if area.H <= 0 || area.W <= 0 {
		return
	}
	n := p.session.stepCount()
	if n == 0 {
		screen.DrawTruncated(area.X+2, area.Y+1, max(4, area.W-4), "No steps yet — press n to add a prompt.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	curIdx := p.dots.focusIdx()
	top := p.editorList.Top()
	if top > max(0, n-area.H) {
		top = max(0, n-area.H)
	}
	if curIdx < top {
		top = curIdx
	} else if curIdx >= top+area.H {
		top = curIdx - area.H + 1
	}

	rendered := 0
	for i := 0; i < area.H; i++ {
		idx := top + i
		if idx >= n {
			break
		}
		rendered++
		step, _ := p.session.stepAt(idx)
		ry := area.Y + i
		isFocused := idx == curIdx

		rowBG := pal.Bg
		if isFocused {
			rowBG = pal.FocusBg
			screen.FillRect(render.Rect{X: area.X, Y: ry, W: area.W, H: 1}, ' ', pal.Text, rowBG, 0)
			screen.SetCell(area.X, ry, vt.Cell{Rune: '▎', FG: pal.Focus, BG: rowBG, Attrs: vt.AttrBold, Width: 1})
		}

		// Fixed 2-cell left star gutter keeps every list row column-aligned
		cx := screen.DrawStarGutter(area.X+1, ry, false, rowBG, pal)
		maxX := area.X + area.W - 1

		check := "[x]"
		checkFG := pal.Emerald
		if !step.Enabled() {
			check = "[ ]"
			checkFG = pal.TextDim
		}
		cx = screen.DrawText(cx, ry, maxX-cx, check+" ", checkFG, rowBG, vt.AttrBold)
		cx = screen.DrawText(cx, ry, maxX-cx, fmt.Sprintf("%2d ", idx+1), pal.Muted, rowBG, 0)

		glyph, glyphFG := dotGlyphAndColor(step, pal)
		cx = screen.DrawText(cx, ry, maxX-cx, string(glyph)+" ", glyphFG, rowBG, vt.AttrBold)

		textFG := pal.Text
		var textAttrs vt.Attr
		if !step.Enabled() {
			textFG = pal.TextDim
		}
		if isFocused {
			textAttrs = vt.AttrBold
		}
		screen.DrawTruncated(cx, ry, max(1, maxX-cx), step.summaryLine(), textFG, rowBG, textAttrs)
		screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: area.X, Y: ry, W: area.W, H: 1},
			Scope: "page", Kind: "row", ID: "step", Index: idx,
		})
	}
	screen.DrawScrollBadge(area.X+area.W-1, area.Y, top, rendered, n, pal, pal.Bg)
}

func (p *Page) drawEditorDetail(screen *render.Screen, area render.Rect, pal render.Palette) {
	if area.H <= 0 || area.W <= 4 {
		return
	}
	x := area.X + 2
	innerW := max(8, area.W-4)
	idx := p.dots.focusIdx()
	step, ok := p.session.stepAt(idx)
	if !ok {
		screen.DrawTruncated(x, area.Y+1, innerW, "Select or add a step to inspect its full prompt.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	st := step.effectiveStatus()
	hx := screen.DrawText(x, area.Y, innerW, fmt.Sprintf("Step #%d ", idx+1), pal.Text, pal.Bg, vt.AttrBold)
	hx = screen.DrawBadge(hx, area.Y, area.X+area.W-2, st, pal.Bg, stepStatusColor(st, pal), true) + 1
	if step.DurationMs() > 0 {
		hx = screen.DrawText(hx, area.Y, max(0, area.X+area.W-2-hx), fmt.Sprintf("%dms", step.DurationMs()), pal.Muted, pal.Bg, 0)
	}

	y := area.Y + 1
	if t := strings.TrimSpace(step.Title()); t != "" && y < area.Y+area.H {
		screen.DrawTruncated(x, y, innerW, t, pal.TextDim, pal.Bg, vt.AttrBold)
		y++
	}
	if y < area.Y+area.H {
		screen.DrawHLine(x, y, innerW, pal.Border, pal.Bg)
		y++
	}
	if y >= area.Y+area.H {
		return
	}

	wrapped := render.Wrap(step.Prompt(), innerW)
	if len(wrapped) == 0 {
		screen.DrawTruncated(x, y, innerW, "(empty prompt — press enter to edit)", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	for i := 0; i < len(wrapped) && y+i < area.Y+area.H; i++ {
		screen.DrawTruncated(x, y+i, innerW, wrapped[i], pal.Text, pal.Bg, 0)
	}
}

func (p *Page) displayTarget(s page.Snapshot) string {
	if t := p.session.targetName(); t != "" {
		return t
	}
	if h := p.session.harnessName(); h != "" {
		return h
	}
	if pid := p.session.pane(); pid != "" {
		if s != nil {
			if title := strings.TrimSpace(s.PaneTitle(pid)); title != "" {
				return title
			}
		}
		return pid
	}
	return ""
}

func stepStatusColor(st string, pal render.Palette) vt.Color {
	var c vt.Color
	switch st {
	case statusRunning:
		c = pal.Cyan
	case statusDone:
		c = pal.Emerald
	case statusNeedsInput:
		c = pal.Amber
	case statusError:
		c = pal.Rose
	case statusSkipped:
		c = pal.TextDim
	default:
		c = pal.Muted
	}
	if c == pal.Focus || c == pal.FocusBg {
		return pal.TextDim
	}
	return c
}
