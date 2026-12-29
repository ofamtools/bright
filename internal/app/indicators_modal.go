package app

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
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

	scrolloff int
	pastEnd   bool
}

func newIndicatorsModalPage(scr *render.Screen) *indicatorsModalPage {
	var groups []render.IndicatorGroup
	if scr != nil {
		groups = scr.AggregateCapturedIndicators()
	}
	return &indicatorsModalPage{
		screen:    scr,
		groups:    groups,
		scrolloff: 2,
	}
}

func indicatorsModalSpec(scr *render.Screen) page.Spec {
	return page.Spec{
		New: func() page.Page { return newIndicatorsModalPage(scr) },
		Keys: []page.Key{
			{Name: "space", Mode: "normal", Intent: page.Command{Name: "toggle_highlight"}},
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
	if live := p.screen.AggregateCapturedIndicators(); len(live) > 0 || len(p.groups) == 0 {
		p.groups = live
	}
	if len(p.groups) == 0 {
		p.cursor, p.scroll = 0, 0
		return
	}
	p.cursor = clampIdx(p.cursor, len(p.groups))
}

func (p *indicatorsModalPage) listRows(boxH int) int {
	previewH := 0
	if boxH >= 14 && len(p.groups) > 0 {
		previewH = min(7, max(4, boxH/3))
	}
	return max(1, boxH-6-previewH)
}

func (p *indicatorsModalPage) settleScroll(boxH int) (int, int) {
	n := len(p.groups)
	if n == 0 {
		p.scroll = 0
		return 0, 0
	}
	vis := p.listRows(boxH)
	p.scroll = list.ClampTopOpt(p.scroll, p.cursor, n, vis, p.scrolloff, p.pastEnd)
	return p.scroll, min(n-1, p.scroll+vis-1)
}

func (p *indicatorsModalPage) Facts(_ page.Snapshot) page.Facts {
	p.refreshGroups()
	h := p.viewH
	if h <= 0 {
		h = 20
	}
	top, bot := p.settleScroll(h)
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

func (p *indicatorsModalPage) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.refreshGroups()
	switch msg := in.(type) {
	case page.Settle:
		p.viewW = msg.W
		p.viewH = msg.H
		p.scrolloff, p.pastEnd = msg.Scrolloff, page.ScrollsPastEnd(s)
		p.settleScroll(msg.H)
		return nil
	case page.Select:
		p.cursor = clampIdx(msg.Index, len(p.groups))
		p.settleScroll(max(12, p.viewH))
		return nil
	case page.Wheel:
		if p.pastEnd && msg.Delta > 0 && p.cursor == len(p.groups)-1 {
			p.scroll += msg.Delta
			p.settleScroll(max(12, p.viewH))
		}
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

	frame := newModalFrame(scr, box, pal)
	frame.setScrollPastEnd(p.pastEnd)
	frame.drawBox(pal.Focus)
	x, iw := frame.innerX(), frame.innerW()

	totalRendered := 0
	for _, g := range p.groups {
		totalRendered += g.Count
	}

	// Header row
	titleY := frame.cursorY()
	hx := frame.drawTitle("◉ Rendered Indicators Help (g ?)", 24)
	summary := fmt.Sprintf("%d types · %d on screen", len(p.groups), totalRendered)
	if hx+2+len(summary) < x+iw {
		scr.DrawBadge(hx+2, titleY, x+iw, summary, pal.Text, pal.SurfaceHi, false)
	}

	// Subtitle + active highlight banner (non-Focus semantic accent)
	activeKey := ""
	if p.screen != nil {
		activeKey = p.screen.HighlightIndicatorKey()
	}
	if activeKey != "" {
		activeLbl, activeTok, activeCnt := activeKey, "cyan", 0
		for _, g := range p.groups {
			if g.Spec.Key == activeKey {
				activeLbl, activeTok, activeCnt = g.Spec.Label, g.Spec.ColorToken, g.Count
				break
			}
		}
		pill := fmt.Sprintf("✦ HIGHLIGHTING: %s ×%d", activeLbl, activeCnt)
		col := render.ResolveIndicatorColor(activeTok, pal)
		subY := frame.cursorY()
		px := scr.DrawBadge(x, subY, x+iw, pill, pal.Bg, col, true)
		if px+2 < x+iw {
			scr.DrawTruncated(px+2, subY, x+iw-(px+2), "c clear · esc keep lit & browse", pal.TextDim, pal.Surface, 0)
		}
		frame.advance(1)
	} else {
		frame.drawSubtitle("Only indicators rendered on this frame (including items covered by overlays)", pal.TextDim)
	}
	frame.drawRule()

	if len(p.groups) == 0 {
		scr.DrawTruncated(x, frame.cursorY()+1, iw, "No status, priority, badge, or dot indicators are rendered on this screen.", pal.Muted, pal.Surface, vt.AttrItalic)
		frame.drawFooter("esc / q close")
		return
	}

	previewH := frame.previewHeight(len(p.groups), 14, min(7, max(4, box.H/3)))
	maxRows := frame.bodyRows(previewH)
	start, _ := frame.clampScroll(p.scroll, p.cursor, len(p.groups), maxRows, p.scrolloff)
	p.scroll = start

	frame.drawRows(start, len(p.groups), p.cursor, maxRows, func(i, _, _, y int, bg vt.Color) {
		grp := p.groups[i]
		indCol := render.ResolveIndicatorColor(grp.Spec.ColorToken, pal)
		cx := x + 2
		cx = scr.DrawText(cx, y, min(22, x+iw-cx), grp.Spec.Glyph+" "+grp.Spec.Label, indCol, bg, vt.AttrBold)
		cx = max(cx+1, x+22)
		cx = scr.DrawText(cx, y, min(6, x+iw-cx), fmt.Sprintf("×%d", grp.Count), pal.Text, bg, vt.AttrBold)
		cx = max(cx+1, x+28)
		cx = scr.DrawText(cx, y, min(12, x+iw-cx), "["+grp.Spec.Category+"]", pal.Muted, bg, 0)
		cx = max(cx+1, x+39)
		if grp.Spec.Key == activeKey && cx+6 < x+iw {
			cx = scr.DrawText(cx, y, min(8, x+iw-cx), "✦ LIT ", indCol, bg, vt.AttrBold)
		}
		if rem := x + iw - cx; rem > 4 {
			scr.DrawTruncated(cx, y, rem, grp.Spec.Meaning, pal.TextDim, bg, 0)
		}
	})

	if previewH > 0 && p.cursor >= 0 && p.cursor < len(p.groups) {
		grp := p.groups[p.cursor]
		heading := fmt.Sprintf("%s %s · %s · ×%d rendered", grp.Spec.Glyph, grp.Spec.Label, grp.Spec.Key, grp.Count)
		var lines []string
		if grp.Spec.Meaning != "" {
			lines = append(lines, render.Wrap(grp.Spec.Meaning, iw)...)
		}
		lines = append(lines, formatIndicatorOwnerLines(grp, iw)...)
		frame.drawPreview(previewH, heading, lines)
	}

	frame.drawFooter("j/k move · space/h/enter highlight owners · c clear · esc close")
}

func formatIndicatorOwnerLines(grp render.IndicatorGroup, width int) []string {
	if len(grp.Owners) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var parts []string
	for _, own := range grp.Owners {
		entry := fmt.Sprintf("row %d col %d", own.OwnerRect.Y+1, own.OwnerRect.X+1)
		switch {
		case own.Label != "" && !own.Ref.IsZero():
			entry = fmt.Sprintf("%s (%s)", own.Label, own.Ref.String())
		case own.Label != "":
			entry = own.Label
		case !own.Ref.IsZero():
			entry = own.Ref.String()
		}
		if !seen[entry] {
			seen[entry] = true
			parts = append(parts, entry)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return render.Wrap("Owners: "+strings.Join(parts, " · "), width)
}

// indicatorsHelpEnabled checks the opt-out setting `ui.indicators_help` (default true).
func (u *uiState) indicatorsHelpEnabled() bool {
	return u.settingBool("ui.indicators_help", true)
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
	if !a.ui.indicatorsHelpEnabled() {
		msg := "Indicators help disabled (setting ui.indicators_help=false)"
		a.ui.setStatus(msg, false)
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
				a.ui.setStatus("Cleared indicator highlight", false)
				return
			}
			a.screen.SetHighlightIndicator(res.Key)
			a.ui.setStatus(fmt.Sprintf("Highlighting %s (×%d on screen) · c clear · esc browse", res.Label, res.Count), false)
		case indicatorsCloseResult:
			a.closeModal()
		}
	})
	return "Opened rendered indicators help", nil
}
