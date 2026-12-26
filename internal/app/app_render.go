package app

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (a *App) renderAndFlush(w io.Writer) {
	start := time.Now()
	a.refreshCacheIfNeeded()
	a.reads.forget()
	a.pollReplayPane()
	a.reconcileExitedPanes()
	a.settleReply()
	a.syncFocusedDots()

	sw, sh := a.screen.Size()
	pal := a.ui.cache.palette
	a.screen.BeginFrame(pal.Bg)
	a.terms.reset()
	a.ui.overlayRect = render.Rect{}

	facts := a.currentFacts()

	// 1. Top Navigation Bar (row 0)
	a.drawTopBar(sw, pal, facts)

	// 2. Main content geometry (rows 1 .. sh-2)
	bodyY := 1
	bodyH := sh - 2
	if bodyH < 4 {
		bodyH = 4
	}
	leftX := 0
	availW := sw

	inspW := 0
	if a.ui.inspectorOpen && availW >= 86 && !a.prototypeFullStage() {
		inspW = 36
		availW -= inspW
	}

	mainRect := a.dockReply(render.Rect{X: leftX, Y: bodyY, W: availW, H: bodyH}, pal)
	switch a.ui.page {
	case pagePrototypes:
		a.drawPrototypesPage(mainRect, pal)
	default:
		a.drawHostedPage(mainRect, pal)
	}

	if inspW > 0 {
		a.drawInspector(render.Rect{X: leftX + availW, Y: bodyY, W: inspW, H: bodyH}, pal, facts)
	}

	// 2b. Snapshot all rendered indicators before overlays/modals cover them, and apply any active highlight.
	a.captureRenderedIndicators()
	a.applyIndicatorHighlight(pal)

	// 3. Universal Reusable Overlay (Palette / Actions / Help / Input)
	if a.ui.overlay != overlayNone {
		a.drawOverlay(render.Rect{X: 0, Y: bodyY, W: sw, H: bodyH}, pal, facts)
	}

	// 3b. Resolve single terminal size owner per paneID, blit clipped VT frames,
	// and draw visible-only locked overlays over secondary viewports.
	a.renderTermViewports(pal)
	a.drawMessageNotice(sw, pal)
	a.drawStepsStrip(sw, sh, pal)

	// 4. Bottom Contextual Key-Hint & Status Bar (row sh-1)
	a.drawBottomBar(sw, sh-1, pal, facts)

	if w == os.Stdout {
		a.syncTerminalMouseMode(w)
	}
	_, _, _ = a.screen.Flush(w)
	a.ui.lastFrameUs = time.Since(start).Microseconds()
	a.ui.frameCount++
}

func (a *App) drawTopBar(sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: 0, W: sw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	x := 1
	x = a.screen.DrawBadge(x, 0, sw, "bright", pal.Bg, pal.Accent, true) + 1

	tabs := a.topBarTabs()
	activeShown := false
	for i, tab := range tabs {
		active := a.isTabActive(tab)
		if active {
			activeShown = true
		}
		label := tab.label
		if tab.num != "" {
			label = a.topTabLabel(tab.num, tab.label, active, sw)
		}
		bg := pal.Accent
		if tab.pinned && tab.color != "" && tab.color != "accent" {
			bg = pal.SemanticColor(tab.color)
		}
		startX := x
		if active {
			x = a.screen.DrawBadge(x, 0, sw-28, label, pal.Bg, bg, true) + 1
		} else {
			fg := pal.Muted
			if tab.pinned {
				fg = pal.TextDim
			}
			x = a.screen.DrawText(x, 0, sw-28-x, label+" ", fg, pal.Surface, 0) + 1
		}
		if tabW := x - startX - 1; tabW > 0 {
			hitID := string(tab.id)
			if tab.id == pageCustom && tab.customID != "" {
				hitID = "custom:" + tab.customID
			}
			a.screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: 0, W: tabW, H: 1},
				Scope: "shell",
				Kind:  "tab",
				ID:    hitID,
				Index: i,
			})
		}
	}
	if !activeShown {
		cur := a.ui.currentPage()
		if cur == pageToday {
			x = a.screen.DrawBadge(x, 0, sw-28, "☀ Today", pal.Bg, pal.Amber, true) + 1
		} else if cur == pageSchedules {
			x = a.screen.DrawBadge(x, 0, sw-28, "⏱ Schedules", pal.Bg, pal.Cyan, true) + 1
		} else if cur == pageCustom {
			title := "Custom Page"
			if cid := a.activeCustomPageID(); cid != "" {
				if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: cid}); ok && rec.Title() != "" {
					title = truncateTitle(rec.Title(), 20)
				} else {
					title = truncateTitle(cid, 20)
				}
			}
			x = a.screen.DrawBadge(x, 0, sw-28, "▤ "+title, pal.Bg, pal.Violet, true) + 1
		} else if a.onWorkTab() >= 0 {
			x = a.screen.DrawBadge(x, 0, sw-28, "⇄ Work", pal.Bg, pal.Cyan, true) + 1
		} else if f, _ := a.hostedFacts(); f.Badge.Text != "" {
			x = a.screen.DrawBadge(x, 0, sw-28, f.Badge.Text, pal.Bg, pal.SemanticColor(f.Badge.Color), true) + 1
		}
	}

	// Right-aligned live status (laid out right-to-left so fluctuating ms width on the
	// leftmost side of the right cluster never shifts the stationary mode/status badges).
	modeLabel := strings.ToUpper(a.ui.majorMode)
	modeBG := pal.SurfaceHi
	modeFG := pal.Cyan
	if a.ui.majorMode == "insert" {
		modeBG = pal.Emerald
		modeFG = pal.Bg
	} else if a.ui.majorMode == "terminal" {
		modeLabel = "LIVE PTY (ctrl+a d)"
		modeBG = pal.Amber
		modeFG = pal.Bg
	} else if facts.MajorMode == "live" {
		modeLabel = "LIVE (ctrl+g)"
		modeBG = pal.Focus
		modeFG = pal.Bg
	}
	rx := sw - 1
	modeW := runewidth.StringWidth(modeLabel) + 2
	rx -= modeW
	if rx > x {
		a.screen.DrawBadge(rx, 0, rx+modeW, modeLabel, modeFG, modeBG, true)
		a.screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: rx, Y: 0, W: modeW, H: 1},
			Scope: "shell",
			Kind:  "badge",
			ID:    "mode",
		})
	}
	if pomo, ok := a.activePomodoro(); ok {
		pst := pomo.StringProp("state")
		if pst == "focus" || pst == "break" || pst == "paused" {
			rem := pomo.IntProp("remainingSec")
			pLabel := fmt.Sprintf("◉ %s %02d:%02d", strings.ToUpper(pst), rem/60, rem%60)
			pBG := pal.Emerald
			if pst == "break" {
				pBG = pal.Amber
			} else if pst == "paused" {
				pBG = pal.Muted
			}
			pw := runewidth.StringWidth(pLabel) + 2
			rx -= pw + 1
			if rx > x {
				a.screen.DrawBadge(rx, 0, rx+pw, pLabel, pal.Bg, pBG, true)
			}
		}
	}
	if label := a.messageBadge(); label != "" {
		w := runewidth.StringWidth(label) + 2
		rx -= w + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+w, label, pal.Bg, a.paneQueueAccent(pal), true)
			a.screen.AddHit(render.HitZone{Rect: render.Rect{X: rx, Y: 0, W: w, H: 1}, Scope: "shell", Kind: "badge", ID: "messages"})
		}
	}
	if label := a.whatsNewBadge(); label != "" {
		w := runewidth.StringWidth(label) + 2
		rx -= w + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+w, label, pal.Bg, pal.Sky, true)
			a.screen.AddHit(render.HitZone{Rect: render.Rect{X: rx, Y: 0, W: w, H: 1}, Scope: "shell", Kind: "badge", ID: "whatsnew"})
		}
	}
	if openQ := a.openAgentQuestionCount(); openQ > 0 {
		qLabel := fmt.Sprintf("? %dQ", openQ)
		qw := runewidth.StringWidth(qLabel) + 2
		rx -= qw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+qw, qLabel, pal.Bg, pal.Amber, true)
			a.screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: rx, Y: 0, W: qw, H: 1},
				Scope: "shell",
				Kind:  "badge",
				ID:    "questions",
			})
		}
	}
	if a.ui.activeProjectFilter != "" {
		pLabel := "@ " + a.ui.activeProjectFilter
		pCol := pal.Cyan
		if proj, ok := a.projectByID(a.ui.activeProjectFilter); ok {
			icon, col, _ := a.projectVisual(proj, pal)
			pLabel = icon + " " + truncateTitle(proj.Title(), 18)
			pCol = col
		}
		pw := runewidth.StringWidth(pLabel) + 2
		rx -= pw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+pw, pLabel, pal.Bg, pCol, true)
		}
	}
	if a.ui.activeTagFilter != "" {
		tLabel := "#" + a.ui.activeTagFilter
		tCol, _ := a.tagColor(a.ui.activeTagFilter, pal)
		tw := runewidth.StringWidth(tLabel) + 2
		rx -= tw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+tw, tLabel, pal.Bg, tCol, true)
		}
	}
	if len(facts.MinorModes) > 0 {
		minorTxt := "λ " + strings.Join(facts.MinorModes, ",")
		mw := runewidth.StringWidth(minorTxt)
		rx -= mw + 1
		if rx > x {
			a.screen.DrawText(rx, 0, mw, minorTxt, pal.Emerald, pal.Surface, 0)
		}
	}
	frameTxt := fmt.Sprintf("%.1fms", float64(a.ui.lastFrameUs)/1000.0)
	fw := runewidth.StringWidth(frameTxt)
	rx -= fw + 2
	if rx > x {
		a.screen.DrawText(rx, 0, fw, frameTxt, pal.Muted, pal.Surface, 0)
	}
}

func (a *App) drawBottomBar(sw, y int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: sw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	x := 1

	if a.ui.searchEditing {
		box := a.searchBox()
		x = a.screen.DrawText(x, y, sw-2, "/ "+box.Text+"  (enter apply · esc clear · Readline)", pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.SetCursor(3+min(box.Caret, sw-6), y, true)
		return
	}
	x = a.drawBottomLeftSysStats(x, y, max(0, sw-x-24), pal)
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, sw, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 2
	}
	if pending := a.keymap.Pending(); pending != "" {
		x = a.screen.DrawBadge(x, y, sw, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.leaderPending || a.cardModalLeader() {
		x = a.screen.DrawBadge(x, y, sw, "LEADER ctrl+a … (d detach · z zoom · [ copy | any outside key)", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.isWinPrefixPending() {
		x = a.screen.DrawBadge(x, y, sw, "WIN ctrl+w … (h/j/k/l/w focus)", pal.Bg, pal.Cyan, true) + 2
	}
	if a.ui.dots.HasFocus() {
		x = a.screen.DrawTruncated(x, y, sw-x, a.ui.dots.Summary(), pal.Bg, pal.Focus, vt.AttrBold) + 2
	}
	if a.ui.statusMsg != "" && x < sw-2 {
		fg := pal.Emerald
		if a.ui.statusIsErr {
			fg = pal.Rose
		}
		x = a.screen.DrawTruncated(x, y, sw/2, a.ui.statusMsg+"  │  ", fg, pal.Surface, vt.AttrBold)
	}

	bindings := a.keymap.ActiveBindings(facts)
	for _, b := range bindings {
		if x >= sw-4 {
			break
		}
		keyFG := pal.Accent
		if strings.HasPrefix(b.Mode, "minor.") {
			keyFG = pal.Amber
		}
		x = a.screen.DrawText(x, y, sw-x, b.Key, keyFG, pal.Surface, vt.AttrBold)
		x = a.screen.DrawText(x, y, sw-x, " "+b.Label+"  ", pal.Muted, pal.Surface, 0)
	}
}
