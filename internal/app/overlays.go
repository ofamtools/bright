package app

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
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
		hdr := "INSPECTOR  " + string(a.ui.page)
		if a.sideTabs.hasKeys() {
			hdr = "INSPECTOR  list of pages"
		}
		if ok {
			hdr += " › " + rec.Kind
		}
		a.screen.DrawTruncated(x, y, w, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		y += 2
	}

	if about := a.focusedAbout(); !ok && !pinned && about != nil {
		a.drawAbout(render.Rect{X: x, Y: y, W: w, H: r.Y + r.H - y}, pal, about)
		return
	}
	if !ok {
		msg := "No focused item"
		if a.sideTabs.hasKeys() {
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
		inspFacts.HasFocus = true
		inspFacts.MinorModes = a.minorModesForFacts(inspFacts)
	}

	// Title + kind/status badge (using noun's live schema icon & color!)
	recIcon, recCol, _ := a.nounStyle(rec.Kind, pal)
	a.screen.DrawText(x, y, 2, recIcon, recCol, pal.Surface, vt.AttrBold)
	a.screen.DrawTruncated(x+2, y, w-2, rec.Title(), pal.Text, pal.Surface, vt.AttrBold)
	y++
	meta := rec.Kind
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
		a.drawTagChips(x, y, x+w, tags, pal)
		y++
	}
	if projs := a.projectsForRecord(rec.Ref()); len(projs) > 0 {
		a.drawProjectChips(x, y, x+w, rec.Ref(), pal)
		y++
	}
	y++

	// TODAY BREAKDOWN (Assigned vs Created & Modified) when inspecting a task on Today
	// or any task that has Today assignment/activity. Opt-out via ui.tasks_today_views.
	if rec.Kind == "task" && a.settingBool(domain.TodayViewsSetting, true) && y < r.Y+r.H-10 {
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
		a.screen.DrawTruncated(x, y, w, "λ "+strings.Join(inspFacts.MinorModes, ", "), pal.Emerald, pal.Surface, 0)
		y += 2
	}

	// TOP ACTIONS from ContextChain (this noun -> this page -> global record actions)
	a.screen.DrawText(x, y, w, "TOP ACTIONS   ; all", pal.Blue, pal.Surface, vt.AttrBold)
	y++
	bindings := a.inspectorTopActions(inspFacts, rec.Kind)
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

	if a.dotStyle() != domain.DotStyleOff {
		dotsMatch := !pinned || a.ui.dots.Owner() == rec.Ref()
		count := ""
		if dotsMatch {
			count = fmt.Sprint(a.ui.dots.Count())
			if a.ui.dots.IsLoading() {
				count = "…"
			} else if a.ui.dots.Error() != "" {
				count = "!"
			}
		} else {
			count = fmt.Sprint(len(a.dotsForRecord(rec)))
		}
		a.screen.DrawTruncated(x, y, w, "DOTS ("+count+")   ,/. focus · g D style", pal.Blue, pal.Surface, vt.AttrBold)
		y++
		a.drawRecordDotStrip(x, y, w, rec, dotsMatch, pal.Surface, pal, "No linked dots (g r to relate)")
		y++
		if dotsMatch && a.ui.dots.HasFocus() {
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
		arts := a.artifactsForPaneOrTask(pID, tID)
		if len(arts) > 0 && y < r.Y+r.H-6 {
			a.screen.DrawText(x, y, w, fmt.Sprintf("ARTIFACTS (%d)  V open", len(arts)), pal.Emerald, pal.Surface, vt.AttrBold)
			y++
			for ai, art := range arts {
				if ai >= 4 || y >= r.Y+r.H-6 {
					break
				}
				artStarred := a.isRecordStarred(art)
				gx := a.drawStarGutter(x, y, artStarred, pal.Surface, pal)
				g, col, _ := a.nounStyle(art.Kind, pal)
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
		valStr := a.propertyText(rec, prop.Name, true)
		if valStr == "" {
			valStr = "—"
		}
		a.screen.DrawTruncated(x, y, 12, prop.Name, pal.Muted, pal.Surface, 0)
		a.screen.DrawTruncated(x+13, y, w-13, valStr, pal.Text, pal.Surface, 0)
		y++
	}
}

// drawOverlay renders the single reusable modal container (Palette, Actions, Help, Input, or Tasks).
// Help describes active bindings in ContextChain order (this noun -> this page -> global -> other).
func (a *App) modalBox(r render.Rect) render.Rect {
	wPct := max(30, min(95, a.settingInt("ui.modal_width_pct", 60)))
	hPct := max(30, min(95, a.settingInt("ui.modal_height_pct", 60)))
	maxW := max(r.W-4, 24)
	maxH := max(r.H-2, 10)
	w := min(maxW, max(r.W*wPct/100, min(64, maxW)))
	h := min(maxH, max(r.H*hPct/100, min(18, maxH)))
	return render.Rect{
		X: r.X + (r.W-w)/2,
		Y: r.Y + (r.H-h)/2,
		W: w,
		H: h,
	}
}

// wrapMultiline wraps multi-paragraph text to width, preserving explicit newlines
// and breaking long unspaced tokens cleanly so modal info never clips off-screen.
func wrapMultiline(text string, width int) []string { return render.Wrap(text, width) }

// windowLine slices a single-line input buffer around its cursor so long queries
// scroll smoothly horizontally instead of hiding characters past width.
func windowLine(text string, cursor, width int) (string, int) {
	return render.WindowLine(text, cursor, width)
}

// drawModalPreview draws a separated wrapped detail pane at the bottom of a modal
// so the focused item's full text, detail, or description is always viewable.
func (a *App) drawModalPreview(x, y, w, h int, heading string, lines []string, pal render.Palette) {
	a.screen.DrawModalPreview(x, y, w, h, heading, lines, pal)
}

func (a *App) drawOverlay(r render.Rect, pal render.Palette, facts domain.Facts) {
	if a.drawHostedModal(r, pal) {
		return
	}
	switch a.ui.overlay {
	case overlayCopyMode:
		a.drawCopyMode(r, pal)
		return
	case overlayAbout:
		a.drawAboutModal(r, pal)
		return
	}
	box := a.modalBox(r)
	a.ui.overlayRect = box
	a.screen.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	switch a.ui.overlay {
	case overlayPalette, overlayActions:
		isActions := a.ui.overlay == overlayActions
		title := "Command Palette — All Actions (:)"
		if isActions {
			title = "Contextual Actions — This Noun · This Page · Global (;)"
			if !a.settingBool("ui.actions_show_global", true) {
				title = "Contextual Actions — This Noun · This Page (;)"
			}
			if dot, ok := a.ui.dots.Focused(); ok {
				title = "Contextual Actions · " + dot.Label + " (;)"
			}
		}
		entries := a.overlayActionItems(facts)
		cur := clampIdx(a.ui.overlayIdx, len(entries))
		a.screen.DrawTruncated(x, y, iw-14, title, pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.drawModalFilterBar(x, y, iw, "INSERT", a.ui.overlayInsert, a.ui.overlayBuf, pal)
		if len(entries) > 0 && a.settingBool("ui.command_target", true) {
			a.drawCommandTarget(x, y+1, iw, entries[cur].spec, pal)
		}
		y += 2

		previewH := 0
		if box.H >= 15 && len(entries) > 0 {
			previewH = 4
		}
		maxRows := max(1, footerY-y-previewH)
		keysFirst := a.settingBool("ui.command_keys_first", true)
		match := a.paletteMatcher()
		showScopes := a.settingBool("ui.actions_group_by_scope", true) && iw >= 56
		start, _ := a.ui.settleOverlayScroll(cur, len(entries), maxRows, a.scrolloff())
		rendered := 0
		for i := start; i < len(entries) && i < start+maxRows; i++ {
			entry := entries[i]
			sp := entry.spec
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			rowX := x + 1
			rowW := iw - 1
			if showScopes {
				const scopeW = 10
				if i == start || entries[i-1].scope != entry.scope {
					a.screen.DrawTruncated(rowX, y, scopeW-1, strings.ToUpper(keymap.ScopeLabel(entry.scope)), pal.Muted, bg, vt.AttrBold)
				}
				rowX += scopeW
				rowW -= scopeW
			}
			idW := min(26, max(16, rowW/4))
			keyW := 12
			if showScopes {
				keyW = 10
			}
			titleW := max(rowW-idW-keyW-2, 8)
			if keysFirst {
				a.screen.DrawTruncated(rowX, y, keyW-1, entry.key, pal.Amber, bg, vt.AttrBold)
				a.drawFound(rowX+keyW, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
				a.drawFound(rowX+rowW-idW, y, idW, sp.ID, pal.Muted, bg, 0, match, pal)
			} else {
				a.drawFound(rowX, y, idW, sp.ID, pal.Cyan, bg, vt.AttrBold, match, pal)
				a.drawFound(rowX+idW+1, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
				a.screen.DrawTruncated(rowX+rowW-keyW, y, keyW, entry.key, pal.Amber, bg, 0)
			}
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(entries), pal, pal.Surface)
		if previewH > 0 {
			entry := entries[cur]
			sp := entry.spec
			head := sp.ID
			if lbl := keymap.ScopeLabel(entry.scope); lbl != "" {
				head += " · " + lbl
			} else if sp.Mode != "" {
				head += " · " + sp.Mode
			}
			if entry.key != "" {
				head += " · key " + entry.key
			}
			var plines []string
			plines = append(plines, wrapMultiline(sp.Title, iw)...)
			if sp.Description != "" {
				plines = append(plines, wrapMultiline(sp.Description, iw)...)
			}
			a.drawModalPreview(x, footerY-previewH, iw, previewH, head, plines, pal)
		}
		if a.ui.overlayInsert {
			a.screen.DrawTruncated(x, footerY, iw, "↑↓/ctrl+n/p move · ctrl+r mode (fuzzy/substr/regex) · enter/esc normal, then enter run", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawTruncated(x, footerY, iw, "j/k/gg/G move · i or / filter · m/ctrl+r mode · enter run · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayHelp:
		facts.MajorMode = a.ui.majorMode
		a.screen.DrawTruncated(x, y, iw-14, "Contextual Help — This Noun · This Page · Global (?)", pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, iw, fmt.Sprintf("Page: %s · Major: %s · Minor: %s", facts.Page, facts.MajorMode, strings.Join(facts.MinorModes, ", ")), pal.Emerald, pal.Surface, 0)
		y += 2
		entries := a.helpEntries(facts)
		cur := clampIdx(a.ui.overlayIdx, len(entries))
		previewH := 0
		if box.H >= 15 && len(entries) > 0 {
			previewH = 3
		}
		maxRows := max(1, footerY-y-previewH)
		showScopes := iw >= 56
		start, _ := a.ui.settleOverlayScroll(cur, len(entries), maxRows, a.scrolloff())
		rendered := 0
		for i := start; i < len(entries) && i < start+maxRows; i++ {
			entry := entries[i]
			b := entry.binding
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			rowX := x + 1
			rowW := iw - 1
			if showScopes {
				const scopeW = 10
				if i == start || entries[i-1].scope != entry.scope {
					a.screen.DrawTruncated(rowX, y, scopeW-1, strings.ToUpper(keymap.ScopeLabel(entry.scope)), pal.Muted, bg, vt.AttrBold)
				}
				rowX += scopeW
				rowW -= scopeW
			}
			keyW := 10
			actW := min(24, max(16, rowW/3))
			lblW := max(rowW-keyW-actW-2, 8)
			a.screen.DrawTruncated(rowX, y, keyW-1, b.Key, pal.Amber, bg, vt.AttrBold)
			a.screen.DrawTruncated(rowX+keyW, y, actW, b.Action, pal.Cyan, bg, 0)
			a.screen.DrawTruncated(rowX+keyW+actW+1, y, lblW, fmt.Sprintf("[%s] %s", b.Mode, a.bindingLabel(b)), pal.TextDim, bg, 0)
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(entries), pal, pal.Surface)
		if previewH > 0 {
			entry := entries[cur]
			b := entry.binding
			head := fmt.Sprintf("%s  ·  %s  ·  %s  ·  [%s]", b.Key, b.Action, keymap.ScopeLabel(entry.scope), b.Mode)
			desc := a.bindingLabel(b)
			if sp, ok := a.catalog.Get(b.Action); ok && sp.Description != "" {
				desc = sp.Title + " — " + sp.Description
			}
			a.drawModalPreview(x, footerY-previewH, iw, previewH, head, wrapMultiline(desc, iw), pal)
		}
		a.screen.DrawTruncated(x, footerY, iw, "j/k/gg/G/ctrl+d/u scroll · esc close", pal.Muted, pal.Surface, 0)
	}
	a.drawPrefix(box, pal)
}

// drawPrefix shows a count, chord, register prefix, or ctrl+x insert sub-mode over the footer of a modal.
func (a *App) drawPrefix(box render.Rect, pal render.Palette) {
	pending := a.keymap.Pending()
	regBadge := ""
	if a.regs != nil {
		regBadge = a.regs.badgeText()
	}
	trigBadge := ""
	if a.triggers != nil {
		trigBadge = a.triggers.badgeText()
	}
	if a.ui.vimCount == 0 && pending == "" && regBadge == "" && trigBadge == "" {
		return
	}
	x, y, maxX := box.X+2, box.Y+box.H-2, box.X+box.W-1
	a.screen.FillRect(render.Rect{X: x, Y: y, W: box.W - 4, H: 1}, ' ', pal.Text, pal.Surface, 0)
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, maxX, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 1
	}
	if pending != "" {
		x = a.screen.DrawBadge(x, y, maxX, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true) + 1
	}
	if trigBadge != "" {
		x = a.screen.DrawBadge(x, y, maxX, trigBadge, pal.Bg, pal.Violet, true) + 1
	}
	if regBadge != "" {
		a.screen.DrawBadge(x, y, maxX, regBadge, pal.Bg, pal.Emerald, true)
	}
}

func fuzzySubseq(hay, needle string) bool {
	_, ok := domain.FuzzySubseq(hay, needle)
	return ok
}

// leaveModalOnPageChange closes the modal that a command list came back to when the command
// opened another page than from, so that it does not cover that page.
func (a *App) leaveModalOnPageChange(modal overlayKind, from pageID) {
	if modal != overlayNone && a.ui.currentOverlay() == modal && a.ui.currentPage() != from {
		a.ui.clearOverlay()
	}
}

func (a *App) handleOverlayKey(k keymap.Key) {
	if a.modalKey(k.Name, a.dialogMode()) {
		return
	}
	switch a.ui.overlay {
	case overlayTasks:
		mode := "normal"
		if a.ui.overlayInsert {
			mode = "insert"
		}
		a.hostedModalKey(overlayTasks, k.Name, mode)
		return
	case overlayHelp:
		if k.Name == "esc" || k.Name == "q" || k.Name == "?" {
			a.ui.overlay = overlayNone
			return
		}
	case overlayPalette, overlayActions:
		facts := a.currentFacts()
		items := a.overlayActionsList(facts)
		if k.Name == "esc" {
			if a.ui.overlayInsert {
				// Step 1: Escape leaves INSERT -> NORMAL inside modal so j/k/gg/G work!
				a.ui.overlayInsert = false
				a.ui.overlayBuf.ClampNormal()
				return
			}
			// Step 2: Escape in NORMAL mode closes the modal.
			a.ui.overlay = a.ui.takeOverlayUnder()
			return
		}
		if k.Name == "enter" {
			if len(items) > 0 {
				chosen := items[clampIdx(a.ui.overlayIdx, len(items))]
				useDot := a.ui.overlay == overlayActions && a.ui.dots.HasFocus()
				under := a.ui.takeOverlayUnder()
				nextOverlay := under
				if strings.HasPrefix(chosen.ID, "ui.page.") || strings.HasPrefix(chosen.ID, "ui.nav.") || chosen.ID == "ui.tasks.modal" || chosen.ID == "ui.today.modal" {
					nextOverlay = overlayNone
				}
				a.ui.overlay = nextOverlay
				defer a.leaveModalOnPageChange(nextOverlay, a.ui.currentPage())
				if useDot {
					target, ok := a.dotActionTarget()
					if !ok {
						a.setStatus("Dot target no longer exists", true)
						return
					}
					a.paletteActionForTarget(chosen, target, true)
				} else {
					a.paletteAction(chosen)
				}
			}
			return
		}
		if a.ui.overlayInsert {
			return
		}
		switch k.Name {
		case "i", "a", "A", "/":
			a.ui.overlayInsert = true
		case "q":
			a.ui.overlay = a.ui.takeOverlayUnder()
		}
	}
}
