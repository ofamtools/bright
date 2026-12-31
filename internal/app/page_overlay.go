package app

import (
	"cmp"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/render"
)

func (u *uiState) modalPage() pageID       { return u.modalPageID }
func (u *uiState) modalPageHeader() string { return u.modalPageTitle }
func (u *uiState) setModalPage(id pageID, title string) {
	u.modalPageID, u.modalPageTitle = id, title
}
func (u *uiState) clearModalPage() {
	u.modalPageID, u.modalPageTitle = "", ""
}
func (u *uiState) omniReturn() bool        { return u.omniReturnPending }
func (u *uiState) setOmniReturn(on bool)   { u.omniReturnPending = on }
func (h *pageHost) setPageModal(id pageID) { h.pageModal = id }
func (h *pageHost) clearPageModal()        { h.pageModal = "" }
func (h *pageHost) pageModalID() pageID    { return h.pageModal }

// pageModalBox computes the centered modal frame (~88% W × 84% H) hosting any built-in/custom page.
func pageModalBox(r render.Rect) render.Rect {
	return centeredModalBox(r, 88, 84)
}

// openPageModal hosts any existing page.Page inside the single reusable overlayPage modal container
// without switching away from the underlying page.
func (a *App) openPageModal(id pageID, title string) bool {
	id = a.ui.shownPage(id)
	if id == "" {
		return false
	}
	if _, ok := a.hosted.page(id); !ok {
		return false
	}
	a.prepareModalPage(id)
	a.hosted.setPageModal(id)
	a.ui.setModalPage(id, cmp.Or(strings.TrimSpace(title), pageName(id)))
	a.ui.setOverlay(overlayPage)
	a.ui.setOverlayInsert(false)
	return true
}

func (a *App) prepareModalPage(id pageID) {
	now := a.frameTime()
	if now.IsZero() {
		now = time.Now()
	}
	switch id {
	case pageQueues, pageCoordination, pageWorktrees, pageRepos, pageDirty:
		a.feedWork(now)
	case pageSystem:
		a.feedSystem(now)
	case pageAudio:
		a.feedAudio(now)
	case pagePulls:
		a.feedPulls()
	case pagePull:
		a.feedPull()
	case pageHelpers:
		a.feedHelpers(now)
	}
}

func (a *App) drawPageModal(r render.Rect, pal render.Palette) bool {
	p, ok := a.hosted.modal(overlayPage)
	if !ok {
		return false
	}
	id := a.ui.modalPage()
	a.prepareModalPage(id)

	box := pageModalBox(r)
	inner := render.Rect{
		X: box.X + 1,
		Y: box.Y + 1,
		W: max(1, box.W-2),
		H: max(1, box.H-2),
	}
	a.do(p, page.Settle{W: inner.W, H: inner.H, Scrolloff: a.ui.scrolloff()})
	if !a.ui.showsOverlay(overlayPage) {
		return true
	}
	a.ui.setOverlayRect(box)

	a.screen.DrawBox(box, pal.Focus, pal.Bg, true)
	title := cmp.Or(a.ui.modalPageHeader(), pageName(id), string(id))
	hint := page.Hint("close", "esc")
	left, right := box.X+2, box.X+box.W-2
	hintW := len(hint)
	if hintW > 0 && right-hintW-4 > left+6 {
		a.screen.DrawBadge(right-hintW-2, box.Y, right, hint, pal.Muted, pal.Bg, false)
		right -= hintW + 4
	}
	a.screen.DrawBadge(left, box.Y, right, title, pal.Bg, pal.Accent, true)

	var terminals []render.Rect
	p.Draw(page.Canvas{
		Screen:   a.screen,
		Area:     inner,
		Palette:  pal,
		Live:     true,
		Terminal: leftOut(&terminals, func(t page.Terminal) { a.drawModalTerminal(t, pal) }),
		Inset:    a.replyInset(replyInCard, pal),
	}, newPageSnapshot(a))
	if f, ok := a.modalFacts(overlayPage); ok && f.Search != nil {
		a.chrome.markMatches(inner, f, terminals, pal)
	}
	a.drawPrefix(box, pal)
	return true
}

func (a *App) handlePageModalKey(k keymap.Key) {
	if k.Name == "esc" {
		if f, ok := a.modalFacts(overlayPage); ok && (f.Editing || f.Extra["drawer"] == "open" || f.Extra["nestedNav"] == "true") {
			if !a.hostedModalKey(overlayPage, "esc", a.ui.dialogMode()) {
				a.tellModal(overlayPage, page.Command{Name: "esc"})
			}
			if af, ok2 := a.modalFacts(overlayPage); ok2 {
				a.ui.setOverlayInsert(af.Editing)
			}
			return
		}
		a.closeModal()
		return
	}
	if a.hostedModalKey(overlayPage, k.Name, a.ui.dialogMode()) {
		if af, ok := a.modalFacts(overlayPage); ok {
			a.ui.setOverlayInsert(af.Editing)
		}
		return
	}
	if a.ui.dialogMode() != "normal" {
		return
	}
	if k.Name == "enter" {
		if f, ok := a.modalFacts(overlayPage); ok && f.HasFocused {
			a.openFromPage(page.Open{Ref: f.Focused.Ref()})
			return
		}
		a.tellModal(overlayPage, page.Command{Name: "activate"})
		return
	}
	a.modalPageBoundKey(k.Name)
}

func (a *App) modalPageBoundKey(name string) bool {
	if name == "" {
		return false
	}
	id := a.ui.modalPage()
	mf, _ := a.modalFacts(overlayPage)
	facts := domain.Facts{
		Page:             string(id),
		MajorMode:        "normal",
		FocusedKind:      mf.Focused.Kind,
		FocusedID:        mf.Focused.ID,
		FocusedProps:     nonEmptyProps(mf.Focused, mf.HasFocused),
		FocusedPropTypes: a.ui.nonEmptyPropTypes(mf.Focused, mf.HasFocused),
		HasFocus:         mf.HasFocused,
		Extra:            maps.Clone(mf.Guards),
	}
	if mf.HasFocused {
		if facts.Extra == nil {
			facts.Extra = map[string]string{}
		}
		facts.Extra["hasFocused"] = "true"
	}
	facts.MinorModes = a.ui.minorModesForFacts(facts)
	facts.AddMinorModes(mf.MinorModes...)
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Key != name {
			continue
		}
		if b.Action == "ui.motion" {
			continue
		}
		a.ui.takeVimCount(0)
		a.executeBoundAction(b.Action, b.Args)
		return true
	}
	return false
}

// resolveOmniPageTarget maps a /slash page target to a hosted pageID and display title for overlayPage.
func (a *App) resolveOmniPageTarget(target string) (pageID, string, bool) {
	raw := strings.TrimSpace(target)
	low := strings.ToLower(raw)
	if low == "" {
		return "", "", false
	}
	if low == "unread" {
		if a.feedFacts().Extra["unread"] != "true" {
			a.tell(pageFeed, feed.Filter("unread"))
		}
		return pageFeed, "Unread Feed", true
	}
	if customID, ok := strings.CutPrefix(raw, "page:"); ok && customID != "" {
		if rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: "page", ID: customID}); err == nil && rec.ID != "" {
			a.tell(pageCustom, page.Show{Record: rec})
			return pageCustom, cmp.Or(rec.Title(), customID), true
		}
	}
	if rec, ok := a.findNamedCustomPage(raw); ok {
		a.tell(pageCustom, page.Show{Record: rec})
		return pageCustom, cmp.Or(rec.Title(), rec.ID), true
	}
	for _, p := range pageOrder {
		if string(p.id) == low || p.num == low {
			id := a.ui.shownPage(p.id)
			return id, cmp.Or(pageName(id), p.label), true
		}
	}
	id := a.ui.shownPage(pageID(low))
	if _, ok := a.hosted.page(id); ok {
		return id, cmp.Or(pageName(id), domain.HumanName(string(id))), true
	}
	for _, p := range a.dashboardOmniPages() {
		if strings.EqualFold(p.ID, low) || strings.EqualFold(p.Token, low) || strings.EqualFold(p.Title, low) {
			if customID, ok := strings.CutPrefix(p.ID, "page:"); ok {
				if rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: "page", ID: customID}); err == nil && rec.ID != "" {
					a.tell(pageCustom, page.Show{Record: rec})
					return pageCustom, cmp.Or(rec.Title(), p.Title), true
				}
			}
			pid := a.ui.shownPage(pageID(p.ID))
			if _, ok := a.hosted.page(pid); ok {
				return pid, cmp.Or(p.Title, pageName(pid)), true
			}
		}
	}
	return "", "", false
}

func (a *App) findNamedCustomPage(name string) (domain.Record, bool) {
	for _, rec := range a.lib.customPagesList() {
		if rec.BoolProp("archived") {
			continue
		}
		if strings.EqualFold(rec.ID, name) || strings.EqualFold(rec.Title(), name) || strings.EqualFold(rec.StringProp("slug"), name) {
			return rec, true
		}
	}
	return domain.Record{}, false
}

// clearOmniReturnAndPageModal clears any pending auto-return to the Dashboard Omni-Composer
// and closes an open overlayPage modal (used when a deeplink navigates away to another page).
func (a *App) clearOmniReturnAndPageModal() {
	a.ui.setOmniReturn(false)
	if a.ui.showsOverlay(overlayPage) {
		a.hosted.clearPageModal()
		a.ui.clearModalPage()
		a.ui.clearOverlay()
	}
}

// maybeReturnToOmniComposer restores focus and Insert mode to the Dashboard Omni-Composer
// after a modal opened from it closes normally without deeplinking elsewhere.
func (a *App) maybeReturnToOmniComposer() {
	if !a.ui.omniReturn() || a.ui.hasOverlay() || !a.ui.onPage(pageDashboard) {
		return
	}
	a.ui.setOmniReturn(false)
	if a.ui.settingBool(domain.DashboardOmniComposerSetting, true) {
		a.tell(pageDashboard, dashboard.Act("compose", ""))
	}
}

// closeOverlayFromDeeplink dismisses any active modal and cancels omni auto-return when
// navigating via an explicit deeplink (page.Open / page.GoTo / switchPage).
func (a *App) closeOverlayFromDeeplink() {
	a.ui.setOmniReturn(false)
	if !a.ui.hasOverlay() {
		return
	}
	a.hosted.clearPageModal()
	a.ui.clearModalPage()
	a.over.dismissOverlayOnMouse()
}
