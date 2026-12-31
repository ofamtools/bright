package app

import (
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/actionbar"
)

const (
	mouseEnableSeq       = "\x1b[?1000h\x1b[?1006h"
	mouseHoverEnableSeq  = "\x1b[?1003h\x1b[?1006h"
	mouseHoverDisableSeq = "\x1b[?1003l\x1b[?1000h\x1b[?1006h"
	mouseDisableSeq      = "\x1b[?1003l\x1b[?1002l\x1b[?1006l\x1b[?1000l"
	doubleClickMax       = 400 * time.Millisecond
)

type mouseState struct {
	terminalEnabled bool
	hoverEnabled    bool // SGR 1003h any-event pointer hover tracking active
	followed        bool // the terminal also reports a move of the pointer during drags
	hoverX          int
	hoverY          int
	hasHover        bool
	hoverZone       render.HitZone
	lastAt          time.Time
	lastScope       string
	lastKind        string
	lastID          string
	lastIndex       int
}

func newMouseState() *mouseState { return &mouseState{} }

func (m *mouseState) isEnabled() bool         { return m != nil && m.terminalEnabled }
func (m *mouseState) setEnabled(on bool)      { m.terminalEnabled = on }
func (m *mouseState) isHoverEnabled() bool    { return m != nil && m.hoverEnabled }
func (m *mouseState) setHoverEnabled(on bool) { m.hoverEnabled = on }
func (m *mouseState) isFollowed() bool        { return m != nil && m.followed }
func (m *mouseState) setFollowed(on bool)     { m.followed = on }
func (m *mouseState) hovered() (render.HitZone, bool) {
	if m == nil || !m.hasHover {
		return render.HitZone{}, false
	}
	return m.hoverZone, true
}
func (m *mouseState) clearHover() bool {
	if m == nil || !m.hasHover {
		return false
	}
	m.hasHover = false
	m.hoverZone = render.HitZone{}
	return true
}
func (m *mouseState) setHover(x, y int, z render.HitZone, has bool) bool {
	if m == nil {
		return false
	}
	m.hoverX, m.hoverY = x, y
	if !has {
		return m.clearHover()
	}
	changed := !m.hasHover ||
		m.hoverZone.Scope != z.Scope ||
		m.hoverZone.Kind != z.Kind ||
		m.hoverZone.ID != z.ID ||
		m.hoverZone.Index != z.Index ||
		m.hoverZone.Sub != z.Sub
	m.hasHover = true
	m.hoverZone = z
	return changed
}
func (m *mouseState) resetClickTracking() { m.lastAt = time.Time{} }
func (m *mouseState) recordClick(z render.HitZone, now time.Time) bool {
	dbl := !m.lastAt.IsZero() &&
		now.Sub(m.lastAt) <= doubleClickMax &&
		m.lastScope == z.Scope &&
		m.lastKind == z.Kind &&
		m.lastID == z.ID &&
		m.lastIndex == z.Index
	if dbl {
		m.lastAt = time.Time{}
		return true
	}
	m.lastAt = now
	m.lastScope = z.Scope
	m.lastKind = z.Kind
	m.lastID = z.ID
	m.lastIndex = z.Index
	return false
}

func (u *uiState) mouseSettingEnabled() bool {
	return u.settingBool("ui.mouse", true)
}

func (a *App) syncTerminalMouseMode(w io.Writer) {
	if w == nil || a.mouse == nil {
		return
	}
	want := a.ui.mouseSettingEnabled()
	wantHover := want && a.mouseHoverWanted()
	defer a.followMouse(w)

	if !want {
		if a.mouse.isEnabled() || a.mouse.isHoverEnabled() {
			_, _ = io.WriteString(w, mouseDisableSeq)
			a.mouse.setEnabled(false)
			a.mouse.setHoverEnabled(false)
			a.mouse.setFollowed(false)
			a.mouse.clearHover()
		}
		return
	}
	if wantHover {
		if !a.mouse.isEnabled() || !a.mouse.isHoverEnabled() {
			_, _ = io.WriteString(w, mouseHoverEnableSeq)
			a.mouse.setEnabled(true)
			a.mouse.setHoverEnabled(true)
		}
		return
	}
	if !a.mouse.isEnabled() {
		_, _ = io.WriteString(w, mouseEnableSeq)
		a.mouse.setEnabled(true)
		a.mouse.setHoverEnabled(false)
	} else if a.mouse.isHoverEnabled() {
		_, _ = io.WriteString(w, mouseHoverDisableSeq)
		a.mouse.setHoverEnabled(false)
		a.mouse.clearHover()
	}
}

func (a *App) handleMouse(k keymap.Key) {
	if !a.ui.mouseSettingEnabled() {
		return
	}
	ev := k.Mouse
	switch ev.Kind {
	case keymap.MouseRelease:
		if k.Name == "mouse:motion" {
			if a.sideTabs.Dragging() {
				a.pullSideRow(ev.X, ev.Y)
			}
			a.handleMouseHover(ev.X, ev.Y)
		} else if k.Name == "mouse:release" {
			a.dropSideEdge(ev.X)
			a.dropSideRow()
		} else {
			a.pullSideRow(ev.X, ev.Y)
		}
		return
	case keymap.MouseWheelUp:
		a.handleMouseWheel(ev.X, ev.Y, -3)
		return
	case keymap.MouseWheelDown:
		a.handleMouseWheel(ev.X, ev.Y, 3)
		return
	case keymap.MousePress:
		if ev.Button != 0 {
			return
		}
		a.handleLeftClick(ev.X, ev.Y)
	}
}

func (a *App) handleMouseHover(x, y int) {
	if a.mouse == nil || !a.mouseHoverWanted() {
		return
	}
	hits := a.screen.HitsAt(x, y)
	if len(hits) == 0 {
		a.mouse.setHover(x, y, render.HitZone{}, false)
		return
	}
	// Prefer topmost shell/actionbar hit when over the bottom bar, otherwise topmost hit.
	chosen := hits[0]
	for _, z := range hits {
		if z.Scope == "shell" && (z.Kind == actionbar.HitKindAction || z.Kind == actionbar.HitKindMenu || z.Kind == actionbar.HitKindModeToggle || z.Kind == actionbar.HitKindContext) {
			chosen = z
			break
		}
	}
	a.mouse.setHover(x, y, chosen, true)
}

func (a *App) handleLeftClick(x, y int) {
	hits := a.screen.HitsAt(x, y)

	// 1. Top navigation bar (pages, pinned tabs, status badges) ALWAYS works — even from live PTY or overlays!
	if y > 0 && a.ui.hasOverlay() && a.ui.currentOverlayRect().Contains(x, y) {
		hits = slices.DeleteFunc(hits, func(z render.HitZone) bool { return z.Scope == "shell" })
	}
	if a.grabSideRow(hits, y) {
		return
	}
	if len(hits) > 0 && isSideZone(hits[0]) {
		a.clickSideTab(hits[0])
		return
	}
	if !a.ui.hasOverlay() {
		a.sideTabs.Leave()
	}
	for _, z := range hits {
		if z.Scope == "shell" && z.Kind == "tab" {
			a.clickTopBarTab(z)
			return
		}
		if z.Scope == "shell" && z.Kind == "badge" {
			a.clickTopBarBadge(z)
			return
		}
		if z.Scope == "shell" && z.Kind == "filter_mode" {
			a.clickFilterModeHit(z)
			return
		}
		if z.Scope == "shell" && a.clickMouseActionBarHit(z) {
			return
		}
	}

	// 2. Active overlay / modal intercepts clicks inside, and closes on click outside.
	if a.ui.hasOverlay() {
		ov := a.ui.currentOverlay()
		rect := a.ui.currentOverlayRect()
		if rect.W > 0 && rect.H > 0 && !rect.Contains(x, y) {
			a.over.dismissOverlayOnMouse()
			a.maybeReturnToOmniComposer()
			return
		}
		// Prefer modal-scoped hits inside the overlay (and page-scoped hits when overlayPage hosts a page).
		for _, z := range hits {
			if z.Scope == "modal" && z.Kind == "filter_mode" {
				a.clickFilterModeHit(z)
				return
			}
			if z.Scope == "modal" || (ov == overlayPage && z.Scope == "page") {
				dbl := a.mouse.recordClick(z, time.Now())
				if ov == overlayAbout {
					a.clickAbout(z, dbl)
					return
				}
				a.tellModal(ov, page.Click{
					Kind: z.Kind, ID: z.ID, Index: z.Index, Sub: z.Sub, X: x, Y: y, Double: dbl,
				})
				if a.over.dialogOpen() {
					a.syncDialogInsert()
				}
				return
			}
			if z.Scope == "term" && z.Sub == 1 {
				dbl := a.mouse.recordClick(z, time.Now())
				if dbl {
					a.attachLivePane(z.ID)
				} else {
					a.tellModal(ov, page.Click{
						Kind: "term", ID: z.ID, Index: z.Index, X: x, Y: y,
					})
				}
				return
			}
		}
		return
	}

	// 3. Live terminal viewports anywhere on the active page.
	for _, z := range hits {
		if z.Scope != "term" || z.Sub == 1 {
			continue
		}
		dbl := a.mouse.recordClick(z, time.Now())
		attachedID, attached := a.ui.attachedTerminal()
		if attached && attachedID == z.ID {
			return
		}
		if attached {
			a.detachLivePane()
		}
		if a.ui.isSearchEditing() {
			a.ui.exitTransientModes()
		}
		a.resetPrefixes()
		a.tell(a.ui.currentPage(), page.Click{
			Kind: "term", ID: z.ID, Index: z.Index, X: x, Y: y, Double: dbl,
		})
		if dbl {
			a.attachLivePane(z.ID)
		}
		return
	}

	if a.clickRefPill(hits) {
		return
	}

	// 4. Active hosted page hit zones (navs, lists, trees, cards, hubs, docks, tabs, cells).
	for _, z := range hits {
		if z.Scope != "page" {
			continue
		}
		if z.Kind == "filter_mode" {
			a.clickFilterModeHit(z)
			return
		}
		dbl := a.mouse.recordClick(z, time.Now())
		if id, attached := a.ui.attachedTerminal(); z.Kind == "noise_free" && attached && id == z.ID {
			return // the chat of the pane that the keys go to
		}
		a.ui.exitTransientModes()
		a.resetPrefixes()
		if z.Kind == "noise_free" && dbl {
			defer a.attachLivePane(z.ID)
		}
		a.tell(a.ui.currentPage(), page.Click{
			Kind: z.Kind, ID: z.ID, Index: z.Index, Sub: z.Sub, X: x, Y: y, Double: dbl,
		})
		return
	}
}

func (a *App) clickFilterModeHit(z render.HitZone) {
	a.mouse.resetClickTracking()
	if z.ID != "" && z.ID != "cycle" {
		a.setModalFilterMode(parseFilterMode(z.ID))
		a.ui.setStatus(a.filterModeMessage(), false)
		return
	}
	kind, on := a.filterKind()
	if f, ok := a.hostedFacts(); !on && z.Scope == "page" && ok {
		kind, on = f.ModeFor, f.ModeFor != "" // a page may show its pill before anything is typed
	}
	if on {
		a.cycleFilterModeOf(kind)
		a.ui.setStatus(a.filterModeMessageOf(kind), false)
	}
}

func (a *App) clickTopBarTab(z render.HitZone) {
	a.mouse.resetClickTracking()
	a.over.dismissOverlayOnMouse()
	a.ui.exitTransientModes()
	a.resetPrefixes()

	if cid, ok := strings.CutPrefix(z.ID, "custom:"); ok && cid != "" {
		a.openCustomPage(cid)
		return
	}
	if z.ID != "" && z.Sub == tabOfPage {
		a.switchPage(pageID(z.ID))
	} else if z.ID != "" {
		a.switchPage(a.frontTab(pageID(z.ID)))
	}
}

func (a *App) clickTopBarBadge(z render.HitZone) {
	a.mouse.resetClickTracking()
	switch z.ID {
	case "pins":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openPagePinsEditor()
	case "pages":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openCustomPagesPicker()
	case "whatsnew":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openWhatsNew()
	case "about":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openAboutModal()
	case "palette":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.executeBoundAction("ui.palette.open", nil)
	case "help":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.executeBoundAction("ui.help.open", nil)
	case "release_blocker":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openReleaseBlockerFix()
	case "messages":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.runAction("ui.message.review", nil)
	case "write.retry", "write.dismiss", "write.open", "ui.page.writes":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		var which map[string]any
		if z.ID != "ui.page.writes" {
			which = map[string]any{"id": strconv.Itoa(z.Index)}
		}
		_ = a.runAction(z.ID, which)
	case "meters":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.ui.setStatus(a.openSystem(partOfMeter(z.Index)).Message, false)
	case "questions":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		a.openNewDecisions()
	case "time_overlay":
		a.over.dismissOverlayOnMouse()
		a.ui.exitTransientModes()
		a.resetPrefixes()
		rec, ok := a.focusedRecord()
		a.openRecordTimeOverlayPicker(rec, ok)
	case "mode":
		if _, attached := a.ui.attachedTerminal(); attached {
			a.ui.detachTerminal()
			a.resetPrefixes()
			a.ui.setStatus("Detached from terminal", false)
			return
		}
		a.ui.exitTransientModes()
		a.resetPrefixes()
	}
}

func (o *overlays) dismissOverlayOnMouse() {
	if !o.ui.hasOverlay() {
		return
	}
	o.ui.detachTerminal()
	for o.dialogOpen() {
		if _, ok := o.hosted.dialogTop(o.ui.currentOverlay()); !ok {
			break
		}
		o.hosted.popDialog()
	}
	if o.ui.showsOverlay(overlayPage) {
		o.hosted.clearPageModal()
		o.ui.clearModalPage()
	}
	o.ui.clearOverlay()
}

func (a *App) handleMouseWheel(x, y, delta int) {
	if delta == 0 {
		return
	}
	hits := a.screen.HitsAt(x, y)

	if a.ui.hasOverlay() {
		ov := a.ui.currentOverlay()
		if ov == overlayAbout {
			a.wheelAbout(delta)
			return
		}
		for _, z := range hits {
			if z.Scope == "term" && z.Sub == 1 {
				// Wheel up scrolls back into history (positive offset); wheel down scrolls toward live (negative).
				a.scrollPaneBy(z.ID, -delta)
				return
			}
		}
		a.tellModal(ov, page.Wheel{Delta: delta, X: x, Y: y})
		a.stepModalCursorByWheel(ov, delta)
		return
	}

	if slices.ContainsFunc(hits, isSideZone) {
		a.sideTabs.Scroll(delta)
		return
	}

	// Scroll live terminal scrollback when wheel is over a terminal viewport.
	for _, z := range hits {
		if z.Scope == "term" && z.Sub == 0 {
			a.scrollPaneBy(z.ID, -delta)
			return
		}
	}

	var hitKind, hitID string
	for _, z := range hits {
		if z.Scope == "page" && z.Kind != refpill.HitKind {
			hitKind, hitID = z.Kind, z.ID
			break
		}
	}
	cur := a.ui.currentPage()
	if hitKind == "noise_free" {
		a.tell(cur, page.Wheel{Delta: delta, Kind: hitKind, ID: hitID, X: x, Y: y})
		return
	}
	before, hasFacts := a.hostedFacts()
	a.tell(cur, page.Wheel{Delta: delta, Kind: hitKind, ID: hitID, X: x, Y: y})
	if hasFacts && before.Cursor.Size > 1 {
		after, ok := a.hostedFacts()
		scrolled := after.Extra["wheel"] == "text" || after.Cursor.HasViewport && after.Cursor.ViewTop != before.Cursor.ViewTop
		if ok && !scrolled && after.Cursor.At == before.Cursor.At {
			step := 1
			if delta < 0 {
				step = -1
			}
			next := clampIdx(before.Cursor.At+step, before.Cursor.Size)
			a.tell(cur, page.Select{Index: next})
		}
	}
}

func (a *App) stepModalCursorByWheel(ov overlayKind, delta int) {
	p, ok := a.hosted.modal(ov)
	if !ok {
		return
	}
	f := p.Facts(newPageSnapshot(a))
	if f.Cursor.Size <= 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	next := clampIdx(f.Cursor.At+step, f.Cursor.Size)
	a.tellModal(ov, page.Select{Index: next})
}
