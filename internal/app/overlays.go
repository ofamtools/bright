package app

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// drawInspector renders the right-hand live Inspector modeled on example.png & e2.png:
// focused item badge, active Emacs minor modes, TOP ACTIONS, and ALL editable PROPERTIES.
func (a *App) drawInspector(r render.Rect, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	a.screen.DrawVLine(r.X, r.Y, r.H, pal.Border, pal.Surface)

	x := r.X + 2
	w := r.W - 3
	y := r.Y + 1

	rec, ok, pinned := a.inspectorRecord()
	if pinned {
		hx := a.screen.DrawText(x, y, max(4, w-10), "INSPECTOR ", pal.Blue, pal.Surface, vt.AttrBold)
		hx = a.screen.DrawBadge(hx, y, x+w, "PINNED", pal.Bg, pal.Amber, true) + 1
		if ok && hx < x+w-2 {
			a.screen.DrawTruncated(hx, y, x+w-hx, "› "+rec.Kind, pal.Blue, pal.Surface, vt.AttrBold)
		}
		y++
		a.screen.DrawTruncated(x, y, w, "g i unpin (live follow)", pal.Muted, pal.Surface, 0)
		y++
	} else {
		hdr := "INSPECTOR  " + string(a.ui.currentPage())
		if a.sideTabs.HasKeys() {
			hdr = "INSPECTOR  list of pages"
		}
		if ok {
			hdr += " › " + rec.Kind
		}
		a.screen.DrawTruncated(x, y, w, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		y += 2
	}

	if about := a.focusedAbout(); !ok && !pinned && about != nil {
		a.chrome.drawAbout(render.Rect{X: x, Y: y, W: w, H: r.Y + r.H - y}, pal, about)
		return
	}
	if !ok {
		msg := "No focused item"
		if a.sideTabs.HasKeys() {
			msg = "This row has no record"
		}
		if pinned {
			msg = "Pinned record no longer exists (g i unpin)"
		}
		a.screen.DrawText(x, y, w, msg, pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	inspFacts := facts
	if pinned {
		inspFacts.FocusedKind = rec.Kind
		inspFacts.FocusedID = rec.ID
		inspFacts.FocusedProps = nonEmptyProps(rec, true)
		inspFacts.FocusedPropTypes = a.ui.nonEmptyPropTypes(rec, true)
		inspFacts.HasFocus = true
		inspFacts.MinorModes = a.ui.minorModesForFacts(inspFacts)
	} else if a.sideTabsFocused() {
		inspFacts.FocusedKind = rec.Kind
		inspFacts.FocusedID = rec.ID
		inspFacts.FocusedProps = nonEmptyProps(rec, true)
		inspFacts.FocusedPropTypes = a.ui.nonEmptyPropTypes(rec, true)
		inspFacts.HasFocus = true
		inspFacts.AddMinorModes(a.ui.minorModesForFacts(inspFacts)...)
		if modeID := a.sideTabPageMinorMode(a.sideTabs.Row()); modeID != "" && !a.ui.isModeDisabled(modeID) {
			inspFacts.AddMinorModes(modeID)
		}
	}

	// Title + kind/status badge (using noun's live schema icon & color!)
	recIcon, recCol, _ := a.ui.nounStyle(rec.Kind, pal)
	a.screen.DrawText(x, y, 2, recIcon, recCol, pal.Surface, vt.AttrBold)
	a.screen.DrawTruncated(x+2, y, w-2, rec.Title(), pal.Text, pal.Surface, vt.AttrBold)
	y++
	y += dotstrip.DrawSubagents(a.screen, x+2, y, w-2, page.PaneOf(rec), pal.Surface, pal, newPageSnapshot(a))
	meta := rec.Kind
	if synth := a.syntheticRecordKind(rec); synth != "" {
		meta += " · " + synth
	}
	if st := rec.StringProp("status"); st != "" {
		meta += " · " + st
	} else if st := rec.StringProp("runStatus"); st != "" {
		meta += " · " + st
	}
	if rec.BoolProp("archived") {
		meta += " · ARCHIVED"
	}
	a.screen.DrawTruncated(x, y, w, meta, recCol, pal.Surface, 0)
	y++
	if tags := rec.Tags(); len(tags) > 0 {
		a.chrome.drawTagChips(x, y, x+w, tags, pal)
		y++
	}
	if projs := a.lib.projectsForRecord(rec.Ref()); len(projs) > 0 {
		a.drawProjectChips(x, y, x+w, rec.Ref(), pal)
		y++
	}
	y++

	// TODAY BREAKDOWN (Assigned vs Created & Modified) when inspecting a task on Today
	// or any task that has Today assignment/activity. Opt-out via ui.tasks_today_views.
	if rec.Kind == "task" && a.ui.settingBool(domain.TodayViewsSetting, true) && y < r.Y+r.H-10 {
		date, onToday, activeView := a.inspectorTodayContext()
		snap := newPageSnapshot(a)
		assigned := page.TodayTasks(snap, date)
		mem := domain.TaskTodayMembership(rec, date, assigned, time.Local)
		if onToday || mem.Any() {
			a.screen.DrawTruncated(x, y, w, "TODAY · "+date, pal.Amber, pal.Surface, vt.AttrBold)
			y++
			aPart := "Not assigned"
			if mem.AssignedOwn {
				aPart = "☀ Assigned"
			} else if mem.Inherited {
				aPart = "☀ Via parent"
			}
			cPart := "No activity"
			switch {
			case mem.Created && mem.Modified:
				cPart = "✎ Created & Mod"
			case mem.Created:
				cPart = "✎ Created"
			case mem.Modified:
				cPart = "✎ Modified"
			}
			a.screen.DrawTruncated(x, y, w, aPart+" · "+cPart, pal.Text, pal.Surface, 0)
			y++
			if onToday && y < r.Y+r.H-8 {
				all := a.ui.cachedTasks()
				aCnt := len(assigned.Rows(all, all))
				cCnt := len(page.TodayActivityTasks(snap, date).Rows(all, all))
				aTxt := fmt.Sprintf("Assigned %d", aCnt)
				cTxt := fmt.Sprintf("Created/Mod %d", cCnt)
				if activeView == domain.TodayViewCreatedModified {
					cTxt = "[" + cTxt + "]"
				} else {
					aTxt = "[" + aTxt + "]"
				}
				a.screen.DrawTruncated(x, y, w, aTxt+" · "+cTxt, pal.TextDim, pal.Surface, 0)
				y++
			}
			y++
		}
	}

	// Active Emacs Minor Modes for this inspected element
	if len(inspFacts.MinorModes) > 0 {
		a.screen.DrawText(x, y, w, "MINOR MODES", pal.Emerald, pal.Surface, vt.AttrBold)
		y++
		for _, line := range render.Wrap("λ "+strings.Join(inspFacts.MinorModes, ", "), max(1, w)) {
			if y >= r.Y+r.H-1 {
				break
			}
			a.screen.DrawTruncated(x, y, w, line, pal.Emerald, pal.Surface, 0)
			y++
		}
		y++
	}

	// TOP ACTIONS from ContextChain (this noun -> this page -> global record actions)
	a.screen.DrawText(x, y, w, "TOP ACTIONS   ; all", pal.Blue, pal.Surface, vt.AttrBold)
	y++
	topFacts := inspFacts
	topFacts.MajorMode = "normal"
	topFacts.OverlayOpen = false
	topFacts.OverlayKind = ""
	bindings := a.inspectorTopActions(topFacts, rec.Kind)
	shown := 0
	for _, b := range bindings {
		if shown >= 6 || y >= r.Y+r.H-8 {
			break
		}
		a.screen.DrawText(x, y, 7, b.Key, pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.DrawTruncated(x+7, y, w-7, a.bindingLabel(b), pal.TextDim, pal.Surface, 0)
		y++
		shown++
	}
	y++

	if a.ui.dotStyle() != domain.DotStyleOff {
		dots := a.dots
		dotsMatch := !pinned || dots.Owner() == rec.Ref()
		// What the strip below holds; subagents with a line of their own are not in it.
		count := fmt.Sprint(len(a.dotsForRecord(rec)))
		if dotsMatch && dots.IsLoading() {
			count = "…"
		} else if dotsMatch && dots.Error() != "" {
			count = "!"
		}
		dotHints := page.JoinHints(
			page.Hint("focus", a.actionKey("dot.prev", ","), a.actionKey("dot.next", ".")),
			page.Hint("style", a.actionKey("dot.cycle_style", defaultDotStyleKey)),
		)
		a.screen.DrawTruncated(x, y, w, "DOTS ("+count+")   "+dotHints, pal.Blue, pal.Surface, vt.AttrBold)
		y++
		dotBudget := max(1, r.Y+r.H-y-4)
		y += a.drawRecordDotStrip(x, y, w, dotBudget, rec, dotsMatch, pal.Surface, pal, "No linked dots (g r to relate)")
		if dotsMatch && dots.HasFocus() && y+1 < r.Y+r.H {
			a.screen.DrawText(x, y, w, "FOCUSED DOT", pal.Blue, pal.Surface, vt.AttrBold)
			y++
			a.drawDotDetail(x, y, w, pal.Surface, pal)
			y++
		}
		y++
	}
	// LINKED ARTIFACTS preview right inside Inspector (when focused on task, turn, or pane)
	if rec.Kind == "task" || rec.Kind == "turn" || rec.Kind == "pane" {
		var pID, tID string
		switch rec.Kind {
		case "task":
			tID = rec.ID
		case "pane":
			pID = rec.ID
			tID = rec.StringProp("taskId")
		default:
			pID = rec.StringProp("paneId")
			tID = rec.StringProp("taskId")
		}
		arts := a.lib.artifactsForPaneOrTask(pID, tID)
		if len(arts) > 0 && y < r.Y+r.H-6 {
			a.screen.DrawText(x, y, w, fmt.Sprintf("ARTIFACTS (%d)  V open", len(arts)), pal.Emerald, pal.Surface, vt.AttrBold)
			y++
			for ai, art := range arts {
				if ai >= 4 || y >= r.Y+r.H-6 {
					break
				}
				artStarred := a.ui.isRecordStarred(art)
				gx := a.chrome.drawStarGutter(x, y, artStarred, pal.Surface, pal)
				g, col, _ := a.ui.nounStyle(art.Kind, pal)
				a.screen.DrawText(gx, y, 2, g, col, pal.Surface, vt.AttrBold)
				artFG, artAttr := starredTextStyle(artStarred, pal.TextDim, 0, pal)
				a.screen.DrawTruncated(gx+2, y, max(4, w-starGutterWidth-2), art.Title(), artFG, pal.Surface, artAttr)
				y++
			}
			y++
		}
	}

	// ALL PROPERTIES (Complete Transparency — zero hidden fields!)
	a.screen.DrawText(x, y, w, "PROPERTIES   e edit", pal.Blue, pal.Surface, vt.AttrBold)
	y++
	for _, prop := range rec.AllProperties() {
		if y >= r.Y+r.H-1 {
			break
		}
		valStr := a.lib.propertyText(rec, prop.Name, true)
		if valStr == "" {
			valStr = "—"
		}
		a.screen.DrawTruncated(x, y, 12, prop.Name, pal.Muted, pal.Surface, 0)
		a.screen.DrawTruncated(x+13, y, w-13, valStr, pal.Text, pal.Surface, 0)
		y++
	}
}

// windowLine slices a single-line input buffer around its cursor so long queries
// scroll smoothly horizontally instead of hiding characters past width.
func windowLine(text string, cursor, width int) (string, int) {
	return render.WindowLine(text, cursor, width)
}

// focusedRecordScopeHeaderFor builds the scope-group header label for THIS RECORD:
// line 1 is "<glyph> <human title>" and line 2 is the noun name.
func (a *App) focusedRecordScopeHeaderFor(kind overlayKind, pal render.Palette) recordScopeHeader {
	var rec domain.Record
	ok := false
	if kind == overlayActions && a.dots.HasFocus() {
		rec, ok = a.dotActionTarget()
	}
	if !ok {
		rec, ok = a.focusedRecord()
	}
	if !ok || rec.Kind == "" {
		return recordScopeHeader{}
	}
	icon, col, tone := a.nounStyle(rec.Kind, pal)
	title := strings.TrimSpace(rec.Title())
	if title == "" {
		title = rec.Kind
	}
	line1 := title
	if icon != "" {
		line1 = icon + " " + title
	}
	return recordScopeHeader{line1: line1, line2: rec.Kind, fg: col, tone: tone}
}

func (a *App) drawOverlay(r render.Rect, pal render.Palette, facts domain.Facts) {
	if a.drawHostedModal(r, pal) {
		return
	}
	switch a.ui.currentOverlay() {
	case overlayCopyMode:
		a.drawCopyMode(r, pal)
	case overlayAbout:
		a.drawAboutModal(r, pal)
	}
}

// drawPrefix shows a paste mode badge, count, chord, register prefix, or ctrl+x insert sub-mode over the footer of a modal.
func (a *App) drawPrefix(box render.Rect, pal render.Palette) {
	pasteBadge := a.ui.pasteBadgeText()
	pending := a.keymap.Pending()
	regBadge, trigBadge := "", ""
	if a.regs != nil {
		regBadge = a.regs.badgeText()
	}
	if a.triggers != nil {
		trigBadge = a.triggers.badgeText()
	}
	cnt := a.ui.currentVimCount()
	if cnt == 0 && pending == "" && regBadge == "" && trigBadge == "" && pasteBadge == "" {
		return
	}
	x, y, maxX := box.X+2, box.Y+box.H-2, box.X+box.W-1
	a.screen.FillRect(render.Rect{X: x, Y: y, W: box.W - 4, H: 1}, ' ', pal.Text, pal.Surface, 0)
	if pasteBadge != "" {
		x = a.screen.DrawBadge(x, y, maxX, pasteBadge, pal.Bg, pal.Amber, true) + 1
	}
	if cnt > 0 {
		x = a.screen.DrawBadge(x, y, maxX, fmt.Sprintf("COUNT: %d", cnt), pal.Bg, pal.Cyan, true) + 1
	}
	if pending != "" {
		x = a.drawChordBadge(x, y, maxX, pending, pal, a.baseFacts()) + 1
	}
	if trigBadge != "" {
		x = a.screen.DrawBadge(x, y, maxX, trigBadge, pal.Bg, pal.Violet, true) + 1
	}
	if regBadge != "" {
		a.screen.DrawBadge(x, y, maxX, regBadge, pal.Bg, pal.Emerald, true)
	}
}

// leaveModalOnPageChange closes the modal that a command list came back to when the command
// opened another page than from, so that it does not cover that page.
func (u *uiState) leaveModalOnPageChange(modal overlayKind, from pageID) {
	if modal != overlayNone && u.currentOverlay() == modal && u.currentPage() != from {
		u.clearOverlay()
	}
}

func (a *App) handleOverlayKey(k keymap.Key) {
	if a.modalKey(k.Name, a.ui.dialogMode()) {
		return
	}
	switch curOverlay := a.ui.currentOverlay(); curOverlay {
	case overlayTasks, overlayChecklist:
		a.hostedModalKey(curOverlay, k.Name, a.ui.dialogMode())
	case overlayPage:
		a.handlePageModalKey(k)
	}
}
