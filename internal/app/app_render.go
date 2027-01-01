package app

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/brandicon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/actionbar"

	"github.com/mattn/go-runewidth"
)

// frameFacts memoizes hostedFacts() during a single renderFrame and tracks cache misses.
type frameFacts struct {
	inFrame    bool
	valid      bool
	ok         bool
	page       pageID
	ver        int64
	facts      page.Facts
	missCount  int
	computing  map[pageID]bool
	hintValid  bool
	hintFacts  domain.Facts
	hintCached []keymap.Binding
}

func (f *frameFacts) enter(id pageID) bool {
	if f.computing[id] {
		return false
	}
	if f.computing == nil {
		f.computing = make(map[pageID]bool, 4)
	}
	f.computing[id] = true
	return true
}

func (f *frameFacts) leave(id pageID) {
	delete(f.computing, id)
}

func (f *frameFacts) active(id pageID) bool {
	return f.computing[id]
}

func (f *frameFacts) begin() {
	f.inFrame = true
	f.valid = false
	f.hintValid = false
	f.missCount = 0
}

func (f *frameFacts) end() {
	f.inFrame = false
	f.valid = false
	f.hintValid = false
}

func (f *frameFacts) invalidate() { f.valid = false; f.hintValid = false }
func (f *frameFacts) misses() int { return f.missCount }

func (f *frameFacts) getHints(facts domain.Facts) ([]keymap.Binding, bool) {
	if f.inFrame && f.hintValid && f.hintFacts.Equal(facts) {
		return f.hintCached, true
	}
	return nil, false
}

func (f *frameFacts) putHints(facts domain.Facts, list []keymap.Binding) {
	if !f.inFrame {
		return
	}
	f.hintFacts, f.hintCached, f.hintValid = facts, list, true
}

func (f *frameFacts) get(id pageID, ver int64) (page.Facts, bool, bool) {
	if f.inFrame && f.valid && f.page == id && f.ver == ver {
		return f.facts, f.ok, true
	}
	return page.Facts{}, false, false
}

func (f *frameFacts) put(id pageID, ver int64, facts page.Facts, ok bool) {
	if !f.inFrame {
		return
	}
	f.missCount++
	f.page, f.ver, f.facts, f.ok, f.valid = id, ver, facts, ok, true
}

func (h *pageHost) beginFrameFacts()     { h.facts.begin() }
func (h *pageHost) endFrameFacts()       { h.facts.end() }
func (h *pageHost) invalidateFacts()     { h.facts.invalidate() }
func (h *pageHost) frameFactMisses() int { return h.facts.misses() }
func (h *pageHost) enterFacts(id pageID) bool {
	return h.facts.enter(id)
}
func (h *pageHost) leaveFacts(id pageID) {
	h.facts.leave(id)
}
func (h *pageHost) factsActive(id pageID) bool {
	return h.facts.active(id)
}
func (h *pageHost) cachedFacts(id pageID, ver int64) (page.Facts, bool, bool) {
	return h.facts.get(id, ver)
}
func (h *pageHost) storeFacts(id pageID, ver int64, f page.Facts, ok bool) {
	h.facts.put(id, ver, f, ok)
}
func (h *pageHost) cachedHints(facts domain.Facts) ([]keymap.Binding, bool) {
	return h.facts.getHints(facts)
}
func (h *pageHost) storeHints(facts domain.Facts, list []keymap.Binding) {
	h.facts.putHints(facts, list)
}

func (a *App) renderAndFlush(w io.Writer) {
	a.renderFrame(w, nil)
}

func (a *App) renderFrame(w io.Writer, timing *frameTiming) {
	start := time.Now()
	a.frame.begin(start)
	a.hosted.beginFrameFacts()
	defer func() {
		a.hosted.endFrameFacts()
		a.frame.end()
	}()
	timing.start()
	a.followRun()
	timing.mark(stageFollowRun)
	a.refreshCacheIfNeeded()
	timing.mark(stageRefreshCache)
	a.pollReplayPane()
	a.reconcileExitedPanes()
	a.settleReply()
	timing.start()
	a.syncFocusedDots()
	timing.mark(stageSyncDots)

	sw, sh := a.screen.Size()
	pal := a.ui.currentPalette()
	a.screen.SetLinksEnabled(a.ui.settingBool("ui.terminal_links", true))
	a.screen.SetIndicatorsEnabled(a.ui.indicatorsHelpEnabled())
	a.screen.BeginFrame(pal.Bg)
	a.terms.reset()
	a.brand.begin()
	a.navAnim.begin()
	if a.splashActive(start) {
		a.brandIcon.Begin(false)
		useImage := w == os.Stdout && a.splashUsesImage()
		a.brandIcon.BeginSplash(useImage)
		if slot, ok := a.drawSplash(sw, sh, pal, start, useImage); ok {
			a.brandIcon.MarkSplash(slot)
		}
		if w == os.Stdout {
			a.syncTerminalMouseMode(w)
		}
		timing.start()
		flushed, _, _ := a.screen.Flush(w)
		timing.mark(stageFlush)
		if w == os.Stdout {
			a.brandIcon.SyncSplash(w, a.screen, flushed)
		}
		elapsed := time.Since(start)
		a.ui.countFrame(elapsed)
		timing.finish(elapsed)
		return
	}
	if w == os.Stdout {
		a.brandIcon.ClearSplash(w)
	}
	a.brandIcon.Begin(w == os.Stdout && brandicon.Wanted(a.ui.settingValue("ui.brand_icon", "auto"), os.Getenv))
	a.ui.setOverlayRect(render.Rect{})

	a.decisions.visit(a.ui.currentPage(), a.navPreviewing(), start)
	timing.start()
	facts := a.currentFacts()
	timing.mark(stageFacts)

	// 1. Top Navigation Bar (row 0)
	sideW := a.sideTabsWidth(sw)
	over := a.sideTabsOverWidth(sw)
	timing.start()
	if a.ui.sideTabsOn() {
		a.drawQuietBar(max(sideW, over), sw, pal, facts)
	} else {
		a.drawTopBar(sw, pal, facts)
	}
	timing.mark(stageDrawTopBar)

	// 2. Main content geometry (rows 1 .. sh-2)
	bodyY := 1
	bodyH := sh - 2
	if bodyH < 4 {
		bodyH = 4
	}
	leftX := sideW
	availW := sw - sideW

	inspW := 0
	if a.ui.isInspectorOpen() && availW >= 86 {
		inspW = 36
		availW -= inspW
	}

	mainRect := a.dockReply(render.Rect{X: leftX, Y: bodyY, W: availW, H: bodyH}, pal)
	timing.start()
	a.drawHostedPage(mainRect, pal)
	timing.mark(stageDrawPage)

	if inspW > 0 {
		a.drawInspector(render.Rect{X: leftX + availW, Y: bodyY, W: inspW, H: bodyH}, pal, facts)
		timing.mark(stageDrawInspector)
	}

	if sideW > 0 && over == 0 {
		a.drawSideTabs(sideW, sh, pal)
		timing.mark(stageDrawSideTabs)
	}

	// 2b. Snapshot all rendered indicators before overlays/modals cover them, and apply any active highlight.
	a.captureRenderedIndicators()
	a.applyIndicatorHighlight(pal)
	a.chrome.drawRecordTimeOverlay(pal)
	if a.ui.bulkMarksEnabled() {
		a.screen.DrawMarks(pal)
	}

	// 3. Universal Reusable Overlay (Palette / Actions / Help / Input)
	if a.ui.hasOverlay() {
		a.drawOverlay(render.Rect{X: 0, Y: bodyY, W: sw, H: bodyH}, pal, facts)
	}
	a.drawInputPrefixPopup(sw, sh, pal)
	a.drawContextMenu(sw, sh, pal)

	// 3b. Resolve single terminal size owner per paneID, blit clipped VT frames,
	// and draw visible-only locked overlays over secondary viewports.
	timing.start()
	a.renderTermViewports(pal)
	a.settleTerminals()
	a.settleLivePaneRead()
	timing.mark(stageRenderTermViewports)
	if over > 0 {
		a.drawSideTabs(over, sh, pal)
		timing.mark(stageDrawSideTabs)
	}
	if err := a.inputFailure.Swap(nil); err != nil {
		a.ui.setStatus((*err).Error(), true)
	}
	a.drawMessageNotice(sw, pal)
	a.drawFailedWrite(sw, pal)
	a.drawStepsStrip(sw, sh, pal)

	// 4. Bottom Contextual Key-Hint & Status Bar (row sh-1)
	timing.start()
	a.drawBottomBar(sw, sh-1, pal, facts)
	timing.mark(stageDrawBottomBar)
	a.settleDecisionNews(start)

	if w == os.Stdout {
		a.syncTerminalMouseMode(w)
	}
	timing.start()
	flushed, _, _ := a.screen.Flush(w)
	timing.mark(stageFlush)
	a.store.Drawn()
	a.brandIcon.Sync(w, a.screen, flushed)
	elapsed := time.Since(start)
	a.ui.countFrame(elapsed)
	timing.finish(elapsed)
}

func (a *App) drawTopBar(sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: 0, W: sw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	if a.ownTopBar() {
		a.drawOwnTopBar(sw, pal, facts)
		return
	}
	open := a.openPageID()
	bar := a.planTopBar(sw, open, a.topBadges(pal, facts), pal)
	x, end := 1, sw-badgesWidth(bar.badges...)
	if !bar.noBrand {
		x = a.drawBrand(x, 0, end, pal) + 1
	}
	current := a.ui.currentTab(bar.tabs, open)
	for i, tab := range bar.tabs {
		if i == bar.pinsAt {
			x = a.chrome.drawBarSign(x, end, pinSign(bar.pins), "pins", pal.TextDim, 0, pal)
		}
		label, active := tab.label, i == current
		if !tab.pinned { // as planTopBar counted it, also for a main page without a number
			label = a.ui.topTabLabel(tab.num, tab.label, active, sw)
		}
		startX := x
		if active {
			bg := pal.Accent
			if tab.pinned && tab.color != "" && tab.color != "accent" {
				bg = pal.SemanticColor(tab.color)
			}
			x = a.screen.DrawBadge(x, 0, end, label, pal.Bg, bg, true) + 1
		} else {
			fg, attr := pal.Muted, vt.Attr(0)
			if tab.pinned {
				fg = pal.TextDim
			}
			if tab.sign != "" {
				fg, attr = pal.Gold, vt.AttrBold
			}
			x = a.screen.DrawText(x, 0, end-x, label+" ", fg, pal.Surface, attr) + 1
		}
		if tabW := x - startX - 1; tabW > 0 {
			a.screen.AddHit(render.HitZone{Rect: render.Rect{X: startX, Y: 0, W: tabW, H: 1}, Scope: "shell", Kind: "tab", ID: tabTarget(tab), Index: i})
			if tab.id == pageQuestions {
				a.runDecisionRow(render.Rect{X: startX, W: tabW, H: 1}, false, pal)
			}
		}
	}
	if bar.pinsAt == len(bar.tabs) {
		x = a.chrome.drawBarSign(x, end, pinSign(bar.pins), "pins", pal.TextDim, 0, pal)
	}
	if b := bar.loose; b.label != "" {
		x = a.screen.DrawBadge(x, 0, end, b.label, b.fg, b.bg, true) + 1
	}
	x = a.chrome.drawBarSign(x, end, a.pageTabs.more(), "pages", pal.Gold, vt.AttrBold, pal)

	a.chrome.drawBarEnd(bar.badges, x, sw, pal, facts)
}

func (c *chrome) chromeKeyHintsOn() bool {
	return c != nil && c.ui != nil && c.ui.settingBool(domain.ChromeKeyHintsSetting, true)
}

func (c *chrome) chromeKey(action string) string {
	if c == nil || c.keymap == nil || action == "" {
		return ""
	}
	raw := c.keymap.KeyFor(action, "normal", domain.Facts{})
	if raw == "" && c.guide != nil {
		if mode := c.guide.actionMode(action); mode != "" && mode != "normal" {
			raw = c.keymap.KeyFor(action, mode, domain.Facts{})
		}
	}
	if raw == "" {
		return ""
	}
	return c.keymap.CompactKey(raw)
}

// drawBarEnd draws the badges at the right of the top bar. x is where the rest of the bar ends.
func (c *chrome) drawBarEnd(badges []topBadge, x, sw int, pal render.Palette, facts domain.Facts) {
	// Right-aligned live status (laid out right-to-left so fluctuating ms width on the
	// leftmost side of the right cluster never shifts the stationary mode/status badges).
	rx := sw
	for _, b := range badges {
		bw := badgeWidth(b)
		rx -= bw + 1
		c.screen.DrawBadge(rx, 0, rx+bw, b.label, b.fg, b.bg, true)
		if b.edge.Shown() {
			c.screen.FillEdge(render.Rect{X: rx, Y: 0, W: bw, H: 1}, b.edge, pal.Bg, pal.Text)
		}
		if b.id != "" {
			c.screen.AddHit(render.HitZone{Rect: render.Rect{X: rx, Y: 0, W: bw, H: 1}, Scope: "shell", Kind: "badge", ID: b.id})
		}
	}
	if c.ui.settingValue("ui.topbar_right_stats", "full") != "full" {
		return
	}
	frameTxt := fmt.Sprintf("%.1fms", c.ui.frameMillis())
	fw := runewidth.StringWidth(frameTxt)
	minorTxt, mw := "", 0
	if len(facts.MinorModes) > 0 {
		minorTxt = "λ " + strings.Join(facts.MinorModes, ",")
		mw = runewidth.StringWidth(minorTxt)
	}
	if c.chromeKeyHintsOn() {
		type chromeKeyPill struct {
			id, key string
		}
		pills := make([]chromeKeyPill, 0, 2)
		if helpKey := c.chromeKey("ui.help.open"); helpKey != "" {
			pills = append(pills, chromeKeyPill{id: "help", key: helpKey})
		}
		if palKey := c.chromeKey("ui.palette.open"); palKey != "" {
			pills = append(pills, chromeKeyPill{id: "palette", key: palKey})
		}
		pillsW := 0
		for _, p := range pills {
			pillsW += runewidth.StringWidth(p.key) + 3
		}
		minorReserve := 0
		if mw > 0 && rx-(mw+1)-max(fw, 8)-2 > x {
			minorReserve = mw + 1
		}
		// Reserve fixed slack for minor modes + frame timing (min 8 cols so fluctuating ms
		// width never flickers or shifts stationary keycaps) plus breathing room after x.
		const topBarKeyHintSlack = 3
		if pillsW > 0 && rx-pillsW-minorReserve-max(fw, 8)-2-topBarKeyHintSlack > x {
			for _, p := range pills {
				pw := runewidth.StringWidth(p.key) + 2
				rx -= pw + 1
				c.screen.DrawBadgeHitZone(rx, 0, rx+pw, p.key, pal.Muted, pal.SurfaceHi, false, "shell", "badge", p.id, -1)
			}
		}
	}
	if mw > 0 {
		if rx-(mw+1) > x {
			rx -= mw + 1
			c.screen.DrawText(rx, 0, mw, minorTxt, pal.Emerald, pal.Surface, 0)
		}
	}
	rx -= fw + 2
	if rx > x {
		c.screen.DrawText(rx, 0, fw, frameTxt, pal.Muted, pal.Surface, 0)
	}
}

func (a *App) drawBottomBar(sw, y int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: sw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	x := 1

	if a.ui.isSearchEditing() {
		a.drawSearchLine(y, sw, pal)
		return
	}
	if a.ui.settingBool("ui.bottombar_sys_stats", true) {
		x = a.drawBottomLeftSysStats(x, y, max(0, sw-x-24), pal)
	}
	a.ui.setStatusRoom(min(sw/2, sw-x))
	if pasteBadge := a.ui.pasteBadgeText(); pasteBadge != "" {
		x = a.screen.DrawBadge(x, y, sw, pasteBadge, pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.currentVimCount() > 0 {
		x = a.screen.DrawBadge(x, y, sw, fmt.Sprintf("COUNT: %d", a.ui.currentVimCount()), pal.Bg, pal.Cyan, true) + 2
	}
	pending := a.keymap.Pending()
	chordHintsShown := false
	if pending != "" {
		chordHintsShown = a.ui.settingBool("ui.chord_hints", true)
		x = a.drawChordBadge(x, y, sw, pending, pal, facts) + 2
	}
	if a.ui.isLeaderPending() || a.cardModalLeader() {
		leaderHints := page.JoinHints(page.Hint("detach", "d"), page.Hint("zoom", "z"), page.Hint("copy", "["))
		x = a.screen.DrawBadge(x, y, sw, "LEADER "+a.ui.muxLeader()+" … ("+leaderHints+" | any outside key)", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.isWinPrefixPending() {
		x = a.screen.DrawBadge(x, y, sw, "WIN "+page.WinPrefix+" … ("+page.Hint("focus", "h", "j", "k", "l", "w")+")", pal.Bg, pal.Cyan, true) + 2
	}
	if a.triggers != nil && a.triggers.active() {
		x = a.screen.DrawBadge(x, y, sw, a.triggers.badgeText(), pal.Bg, pal.Violet, true) + 2
	}
	if a.regs != nil && a.regs.hasPending() {
		x = a.screen.DrawBadge(x, y, sw, a.regs.badgeText(), pal.Bg, pal.Emerald, true) + 2
	}
	if marked := a.ui.markedBadge(a.actionKey("bulk.apply", defaultBulkKey), a.actionKey("record.clear_marks", defaultClearMarksKey)); marked != "" {
		x = a.screen.DrawBadge(x, y, sw, marked, pal.Bg, pal.Emerald, true) + 2
	}
	x = a.drawActiveFilterBar(x, y, sw, pal)
	if a.dots.HasFocus() {
		x = a.screen.DrawTruncated(x, y, sw-x, a.dots.Summary(), pal.Bg, pal.Focus, vt.AttrBold) + 2
	}
	if msg, isErr := a.ui.status(); msg != "" && x < sw-2 {
		fg := pal.Emerald
		if isErr {
			fg = pal.Rose
		}
		x = a.screen.DrawTruncated(x, y, sw/2, msg+"  │  ", fg, pal.Surface, vt.AttrBold)
	}

	if chordHintsShown {
		return
	}
	hintsMode := a.ui.settingValue("ui.bottombar_hints", "contextual")
	if hintsMode == "off" {
		return
	}
	var handled bool
	if x, handled = a.drawMouseBottomBar(x, y, sw, pal, facts); handled {
		return
	}
	right := sw - 1
	if meter := a.activeContextMeter(facts); meter != nil {
		mw := actionbar.MeasureContextMeter(*meter)
		if mw > 0 && right-mw > x+12 {
			right -= mw
			actionbar.DrawContextMeter(a.screen.Core(), right, y, right+mw, *meter, pal.Surface, pal)
			right--
		}
	}
	bindings := a.hintBindings(facts)
	if hintsMode == "compact" && len(bindings) > 4 {
		bindings = bindings[:4]
	}
	for _, b := range bindings {
		if x >= right-4 {
			break
		}
		keyFG := pal.Accent
		if strings.HasPrefix(b.Mode, "minor.") {
			keyFG = pal.Amber
		}
		x = a.screen.DrawText(x, y, right-x, b.Key, keyFG, pal.Surface, vt.AttrBold)
		x = a.screen.DrawText(x, y, right-x, " "+a.bindingLabel(b)+"  ", pal.Muted, pal.Surface, 0)
	}
}

// drawChordBadge renders the active pending-chord badge and, when ui.chord_hints is
// enabled, live matching subkey continuations resolved from the active keymap.
func (a *App) drawChordBadge(x, y, maxX int, pending string, pal render.Palette, facts domain.Facts) int {
	x = a.screen.DrawBadge(x, y, maxX, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true)
	if !a.ui.settingBool("ui.chord_hints", true) || x >= maxX-6 {
		return x
	}
	matches := a.keymap.PendingBindings(pending, facts)
	if len(matches) == 0 {
		return x
	}
	x++ // space after badge
	drawn := 0
	for _, b := range matches {
		rest := strings.TrimSpace(strings.TrimPrefix(b.Key, pending))
		if rest == "" {
			continue
		}
		lbl := a.bindingLabel(b)
		if drawn > 0 {
			sep := " · "
			if x+runewidth.StringWidth(sep)+5 >= maxX {
				break
			}
			x = a.screen.DrawTruncated(x, y, maxX-x, sep, pal.Muted, pal.Surface, 0)
		}
		keyCap := "[" + rest + "]"
		capW := runewidth.StringWidth(keyCap)
		if x+capW+2 >= maxX {
			break
		}
		keyFG := pal.Accent
		if strings.HasPrefix(b.Mode, "minor.") {
			keyFG = pal.Amber
		}
		x = a.screen.DrawTruncated(x, y, maxX-x, keyCap, keyFG, pal.Surface, vt.AttrBold)
		if lbl != "" && x+2 < maxX {
			x = a.screen.DrawTruncated(x, y, maxX-x, " "+lbl, pal.Text, pal.Surface, 0)
		}
		drawn++
	}
	return x
}
