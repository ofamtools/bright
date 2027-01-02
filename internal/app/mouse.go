package app

import (
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
)

func (u *uiState) mouseSettingEnabled() bool {
	return u.settingBool("ui.mouse", true)
}

func (a *App) syncTerminalMouseMode(w io.Writer) {
	if w == nil || a.mouse == nil {
		return
	}
	want := a.ui.mouseSettingEnabled()
	a.mouse.SyncTerminal(w, want, want && a.mouseHoverWanted(), a.sideTabs.Dragging())
}

func (a *App) handleMouse(k keymap.Key) {
	if !a.ui.mouseSettingEnabled() {
		return
	}
	ev := k.Mouse
	switch ev.Kind {
	case keymap.MouseRelease:
		if k.Name == "mouse:motion" {
			a.handleMouseMotionFast(ev.X, ev.Y)
		} else if k.Name == "mouse:release" {
			a.dropSideEdge(ev.X)
			a.dropSideRow()
		} else {
			a.pullSideRow(ev.X, ev.Y)
		}
		return
	case keymap.MouseWheelUp:
		if a.handleContextMenuWheel(-1) || a.handlePrefixPopupWheel(-1) {
			return
		}
		a.handleMouseWheel(ev.X, ev.Y, -3)
		return
	case keymap.MouseWheelDown:
		if a.handleContextMenuWheel(1) || a.handlePrefixPopupWheel(1) {
			return
		}
		a.handleMouseWheel(ev.X, ev.Y, 3)
		return
	case keymap.MousePress:
		if ev.Button == 2 {
			a.handleRightClick(ev.X, ev.Y)
			return
		}
		if ev.Button != 0 {
			return
		}
		if a.handleContextMenuClick(ev.X, ev.Y) {
			return
		}
		a.handleLeftClick(ev.X, ev.Y)
	}
}

func (a *App) handleRightClick(x, y int) {
	if a.contextMenuOpen() {
		a.closeContextMenu()
	}
	// Focus any row under the pointer before opening the contextual menu.
	for _, z := range a.screen.HitsAt(x, y) {
		if z.Scope == "page" && (z.Kind == sheet.ZoneRow || z.Kind == sheet.ZoneRowMenu) {
			a.tellShown(page.Click{Kind: z.Kind, ID: z.ID, Index: z.Index, X: x, Y: y})
			break
		}
	}
	a.openRowContextMenu(x, y)
}

func motionOnlyKeyBatch(keys []keymap.Key) bool {
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		if k.Name != "mouse:motion" {
			return false
		}
	}
	return true
}

// handleMouseMotionFast handles SGR mouse motion events with zero cache/DB overhead
// and returns true ONLY when visual hover or drag state actually changed.
func (a *App) handleMouseMotionFast(x, y int) bool {
	if !a.ui.mouseSettingEnabled() {
		return false
	}
	if open, changed := a.handleContextMenuHover(x, y); open {
		return changed
	}
	if a.sideTabs.Dragging() {
		a.pullSideRow(x, y)
		return true
	}
	return a.handleMouseHover(x, y)
}

func (a *App) handleMouseHover(x, y int) bool {
	if a.mouse == nil || !a.mouseHoverWanted() {
		return false
	}
	return a.mouse.PickHoverZone(x, y, a.screen.HitsAt(x, y))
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
		if !a.ui.hasOverlay() && z.Scope == "page" && a.clickRowMenuHit(z, x, y) {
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
			if a.clickSubagentZone(z) {
				return
			}
			if z.Scope == "modal" || (ov == overlayPage && z.Scope == "page") {
				dbl := a.mouse.RecordClick(z, time.Now())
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
				dbl := a.mouse.RecordClick(z, time.Now())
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
		dbl := a.mouse.RecordClick(z, time.Now())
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

	if slices.ContainsFunc(hits, a.clickSubagentZone) {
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
		dbl := a.mouse.RecordClick(z, time.Now())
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
	a.mouse.ResetClickTracking()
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
	a.mouse.ResetClickTracking()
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
	a.mouse.ResetClickTracking()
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
