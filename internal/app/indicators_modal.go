package app

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const overlayIndicators overlayKind = "indicators"

type indicatorsHighlightResult struct {
	Key    string
	Label  string
	Count  int
	Active bool
}

type indicatorsCloseResult struct{}

type indicatorsModalPage struct {
	screen *render.Screen
	groups []render.IndicatorGroup
	cursor int
	scroll int
	viewW  int
	viewH  int
}

func newIndicatorsModalPage(scr *render.Screen) *indicatorsModalPage {
	var groups []render.IndicatorGroup
	if scr != nil {
		groups = scr.AggregateCapturedIndicators()
	}
	return &indicatorsModalPage{
		screen: scr,
		groups: groups,
	}
}

func indicatorsModalSpec(scr *render.Screen) page.Spec {
	return page.Spec{
		New: func() page.Page { return newIndicatorsModalPage(scr) },
		Keys: []page.Key{
			{Name: "space", Mode: "normal", Intent: page.Command{Name: "toggle_highlight"}},
			{Name: " ", Mode: "normal", Intent: page.Command{Name: "toggle_highlight"}},
			{Name: "enter", Mode: "normal", Intent: page.Command{Name: "toggle_highlight"}},
			{Name: "h", Mode: "normal", Intent: page.Command{Name: "toggle_highlight"}},
			{Name: "c", Mode: "normal", Intent: page.Command{Name: "clear_highlight"}},
			{Name: "esc", Mode: "normal", Intent: page.Command{Name: "close"}},
			{Name: "q", Mode: "normal", Intent: page.Command{Name: "close"}},
		},
	}
}

func (p *indicatorsModalPage) refreshGroups() {
	if p.screen == nil {
		return
	}
	live := p.screen.AggregateCapturedIndicators()
	if len(live) > 0 || len(p.groups) == 0 {
		p.groups = live
	}
	if len(p.groups) == 0 {
		p.cursor = 0
		p.scroll = 0
		return
	}
	if p.cursor >= len(p.groups) {
		p.cursor = len(p.groups) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
}

func (p *indicatorsModalPage) listRows(boxH int) int {
	previewH := 0
	if boxH >= 14 && len(p.groups) > 0 {
		previewH = min(7, max(4, boxH/3))
	}
	return max(1, boxH-6-previewH)
}

func (p *indicatorsModalPage) settleScroll(boxH, scrolloff int) (int, int) {
	n := len(p.groups)
	if n == 0 {
		p.scroll = 0
		return 0, 0
	}
	vis := p.listRows(boxH)
	if vis >= n {
		p.scroll = 0
		return 0, n - 1
	}
	so := max(0, min(scrolloff, vis/2))
	if p.cursor-so < p.scroll {
		p.scroll = max(0, p.cursor-so)
	}
	if p.cursor+so >= p.scroll+vis {
		p.scroll = min(n-vis, p.cursor+so-vis+1)
	}
	p.scroll = max(0, min(p.scroll, n-vis))
	return p.scroll, min(n-1, p.scroll+vis-1)
}

func (p *indicatorsModalPage) Facts(_ page.Snapshot) page.Facts {
	p.refreshGroups()
	h := p.viewH
	if h <= 0 {
		h = 20
	}
	top, bot := p.settleScroll(h, 2)
	return page.Facts{
		Editing: false,
		Cursor: page.Cursor{
			At:          p.cursor,
			Size:        len(p.groups),
			Chrome:      6,
			RowHeight:   1,
			Columns:     1,
			ViewTop:     top,
			ViewBottom:  bot,
			HasViewport: len(p.groups) > 0,
		},
	}
}

func (p *indicatorsModalPage) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	p.refreshGroups()
	switch msg := in.(type) {
	case page.Settle:
		p.viewW = msg.W
		p.viewH = msg.H
		p.settleScroll(msg.H, msg.Scrolloff)
		return nil
	case page.Select:
		if len(p.groups) == 0 {
			p.cursor = 0
			return nil
		}
		p.cursor = max(0, min(msg.Index, len(p.groups)-1))
		p.settleScroll(max(12, p.viewH), 2)
		return nil
	case page.Column:
		// In picker mode, `h` routes as Column{Step: -1} -> toggle highlight on focused indicator.
		if msg.Step < 0 {
			return p.toggleFocusedHighlight()
		}
		return nil
	case page.Command:
		switch msg.Name {
		case "toggle_highlight":
			return p.toggleFocusedHighlight()
		case "clear_highlight":
			return []page.Effect{page.Result{Value: indicatorsHighlightResult{Active: false}}}
		case "close":
			return []page.Effect{page.Result{Value: indicatorsCloseResult{}}}
		}
	}
	return nil
}

func (p *indicatorsModalPage) toggleFocusedHighlight() []page.Effect {
	if len(p.groups) == 0 || p.cursor < 0 || p.cursor >= len(p.groups) {
		return nil
	}
	grp := p.groups[p.cursor]
	active := true
	if p.screen != nil && p.screen.HighlightIndicatorKey() == grp.Spec.Key {
		active = false
	}
	return []page.Effect{page.Result{Value: indicatorsHighlightResult{
		Key:    grp.Spec.Key,
		Label:  grp.Spec.Label,
		Count:  grp.Count,
		Active: active,
	}}}
}

func (p *indicatorsModalPage) Draw(c page.Canvas, _ page.Snapshot) {
	scr := c.Screen
	pal := c.Palette
	box := c.Area
	if scr == nil || box.W < 16 || box.H < 8 {
		return
	}

	// Pause indicator recording while painting the modal so the modal's own badges
	// never pollute the underlying screen's captured rendered indicators.
	scr.SetIndicatorRecording(false)
	defer scr.SetIndicatorRecording(true)

	p.refreshGroups()
	p.viewW = box.W
	p.viewH = box.H

	scr.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	totalRendered := 0
	for _, g := range p.groups {
		totalRendered += g.Count
	}

	// Header row
	hx := scr.DrawTruncated(x, y, max(12, iw-24), "◉ Rendered Indicators Help (g ?)", pal.Accent, pal.Surface, vt.AttrBold)
	summary := fmt.Sprintf("%d types · %d on screen", len(p.groups), totalRendered)
	if hx+2+len(summary) < x+iw {
		scr.DrawBadge(hx+2, y, x+iw, summary, pal.Text, pal.SurfaceHi, false)
	}
	y++

	// Subtitle + active highlight banner (non-Focus semantic accent)
	activeKey := ""
	if p.screen != nil {
		activeKey = p.screen.HighlightIndicatorKey()
	}
	if activeKey != "" {
		activeLbl := activeKey
		activeTok := "cyan"
		activeCnt := 0
		for _, g := range p.groups {
			if g.Spec.Key == activeKey {
				activeLbl = g.Spec.Label
				activeTok = g.Spec.ColorToken
				activeCnt = g.Count
				break
			}
		}
		pill := fmt.Sprintf("✦ HIGHLIGHTING: %s ×%d", activeLbl, activeCnt)
		col := render.ResolveIndicatorColor(activeTok, pal)
		px := scr.DrawBadge(x, y, x+iw, pill, pal.Bg, col, true)
		if px+2 < x+iw {
			scr.DrawTruncated(px+2, y, x+iw-(px+2), "c clear · esc keep lit & browse", pal.TextDim, pal.Surface, 0)
		}
	} else {
		scr.DrawTruncated(x, y, iw, "Only indicators rendered on this frame (including items covered by overlays)", pal.TextDim, pal.Surface, 0)
	}
	y++
	scr.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	if len(p.groups) == 0 {
		scr.DrawTruncated(x, y+1, iw, "No status, priority, badge, or dot indicators are rendered on this screen.", pal.Muted, pal.Surface, vt.AttrItalic)
		scr.DrawTruncated(x, footerY, iw, "esc / q close", pal.Muted, pal.Surface, 0)
		return
	}

	previewH := 0
	if box.H >= 14 {
		previewH = min(7, max(4, box.H/3))
	}
	maxRows := max(1, footerY-y-previewH)
	start, _ := p.settleScroll(box.H, 2)

	rendered := 0
	for i := start; i < len(p.groups) && rendered < maxRows; i++ {
		grp := p.groups[i]
		focused := i == p.cursor
		bg := pal.Surface
		if focused {
			bg = pal.FocusBg
			scr.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
			scr.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		indCol := render.ResolveIndicatorColor(grp.Spec.ColorToken, pal)
		cx := x + 2
		// Colored swatch glyph + label
		swatch := grp.Spec.Glyph + " " + grp.Spec.Label
		cx = scr.DrawText(cx, y, min(22, x+iw-cx), swatch, indCol, bg, vt.AttrBold)
		cx = max(cx+1, x+22)

		// Live rendered count (×N)
		cntTxt := fmt.Sprintf("×%d", grp.Count)
		cx = scr.DrawText(cx, y, min(6, x+iw-cx), cntTxt, pal.Text, bg, vt.AttrBold)
		cx = max(cx+1, x+28)

		// Category tag
		catTxt := "[" + grp.Spec.Category + "]"
		cx = scr.DrawText(cx, y, min(12, x+iw-cx), catTxt, pal.Muted, bg, 0)
		cx = max(cx+1, x+39)

		// Highlighted state marker
		if grp.Spec.Key == activeKey && cx+6 < x+iw {
			cx = scr.DrawText(cx, y, min(8, x+iw-cx), "✦ LIT ", indCol, bg, vt.AttrBold)
		}

		// Plain-English meaning preview
		if rem := x + iw - cx; rem > 4 {
			scr.DrawTruncated(cx, y, rem, grp.Spec.Meaning, pal.TextDim, bg, 0)
		}
		y++
		rendered++
	}

	scr.DrawScrollBadge(x+iw, box.Y+1, start, rendered, len(p.groups), pal, pal.Surface)

	if previewH > 0 && p.cursor >= 0 && p.cursor < len(p.groups) {
		grp := p.groups[p.cursor]
		heading := fmt.Sprintf("%s %s · %s · ×%d rendered", grp.Spec.Glyph, grp.Spec.Label, grp.Spec.Key, grp.Count)
		var lines []string
		if grp.Spec.Meaning != "" {
			lines = append(lines, render.Wrap(grp.Spec.Meaning, iw)...)
		}
		ownerLines := formatIndicatorOwnerLines(grp, iw)
		lines = append(lines, ownerLines...)
		scr.DrawModalPreview(x, footerY-previewH, iw, previewH, heading, lines, pal)
	}

	scr.DrawTruncated(x, footerY, iw, "j/k move · space/h/enter highlight owners · c clear · esc close", pal.Muted, pal.Surface, 0)
}

func formatIndicatorOwnerLines(grp render.IndicatorGroup, width int) []string {
	if len(grp.Owners) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var parts []string
	for _, own := range grp.Owners {
		var entry string
		switch {
		case own.Label != "" && !own.Ref.IsZero():
			entry = fmt.Sprintf("%s (%s)", own.Label, own.Ref.String())
		case own.Label != "":
			entry = own.Label
		case !own.Ref.IsZero():
			entry = own.Ref.String()
		default:
			entry = fmt.Sprintf("row %d col %d", own.OwnerRect.Y+1, own.OwnerRect.X+1)
		}
		if seen[entry] {
			continue
		}
		seen[entry] = true
		parts = append(parts, entry)
	}
	if len(parts) == 0 {
		return nil
	}
	return render.Wrap("Owners: "+strings.Join(parts, " · "), width)
}

// indicatorsHelpEnabled checks the opt-out setting `ui.indicators_help` (default true).
func (a *App) indicatorsHelpEnabled() bool {
	return a.settingBool("ui.indicators_help", true)
}

// captureRenderedIndicators snapshots every indicator drawn on the current frame BEFORE
// overlays/modals draw so covered indicators are still counted and inspectable.
func (a *App) captureRenderedIndicators() {
	if a == nil || a.screen == nil {
		return
	}
	a.screen.CaptureIndicators()
}

// applyIndicatorHighlight paints the active non-Focus indicator highlight over every
// matching OwnerRect on screen before overlays draw.
func (a *App) applyIndicatorHighlight(pal render.Palette) {
	if a == nil || a.screen == nil {
		return
	}
	if key := a.screen.HighlightIndicatorKey(); key != "" {
		a.screen.HighlightIndicator(key, pal)
	}
}

// openIndicatorsModal opens the Rendered Indicators Help modal over the current screen.
func (a *App) openIndicatorsModal() (string, error) {
	if !a.indicatorsHelpEnabled() {
		msg := "Indicators help disabled (setting ui.indicators_help=false)"
		a.setStatus(msg, false)
		return msg, nil
	}
	if a.screen != nil && len(a.screen.CapturedIndicators()) == 0 {
		a.screen.CaptureIndicators()
	}
	a.openDialog(overlayIndicators, indicatorsModalSpec(a.screen), func(answer any) {
		switch res := answer.(type) {
		case indicatorsHighlightResult:
			if a.screen == nil {
				return
			}
			if !res.Active || res.Key == "" {
				a.screen.ClearHighlightIndicator()
				a.setStatus("Cleared indicator highlight", false)
				return
			}
			a.screen.SetHighlightIndicator(res.Key)
			a.setStatus(fmt.Sprintf("Highlighting %s (×%d on screen) · c clear · esc browse", res.Label, res.Count), false)
		case indicatorsCloseResult:
			a.closeModal()
		}
	})
	return "Opened rendered indicators help", nil
}
