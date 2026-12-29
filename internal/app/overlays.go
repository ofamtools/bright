package app

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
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
		inspFacts.HasFocus = true
		inspFacts.MinorModes = a.ui.minorModesForFacts(inspFacts)
	}

	// Title + kind/status badge (using noun's live schema icon & color!)
	recIcon, recCol, _ := a.ui.nounStyle(rec.Kind, pal)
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
		a.screen.DrawTruncated(x, y, w, "λ "+strings.Join(inspFacts.MinorModes, ", "), pal.Emerald, pal.Surface, 0)
		y += 2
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
		count := ""
		if dotsMatch {
			count = fmt.Sprint(dots.Count())
			if dots.IsLoading() {
				count = "…"
			} else if dots.Error() != "" {
				count = "!"
			}
		} else {
			count = fmt.Sprint(len(a.dotsForRecord(rec)))
		}
		a.screen.DrawTruncated(x, y, w, "DOTS ("+count+")   ,/. focus · g D style", pal.Blue, pal.Surface, vt.AttrBold)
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

// focusedRecordScopeHeader builds the 2-line left-gutter label for the THIS RECORD group:
// line 1 is "<glyph> <human title>" and line 2 is the noun name.
func (a *App) focusedRecordScopeHeader(pal render.Palette) recordScopeHeader {
	var rec domain.Record
	ok := false
	if a.ui.currentOverlay() == overlayActions && a.dots.HasFocus() {
		rec, ok = a.dotActionTarget()
	}
	if !ok {
		rec, ok = a.focusedRecord()
	}
	if !ok || rec.Kind == "" {
		return recordScopeHeader{}
	}
	icon, col, _ := a.nounStyle(rec.Kind, pal)
	title := strings.TrimSpace(rec.Title())
	if title == "" {
		title = rec.Kind
	}
	line1 := title
	if icon != "" {
		line1 = icon + " " + title
	}
	return recordScopeHeader{line1: line1, line2: rec.Kind, fg: col}
}

func (a *App) drawOverlay(r render.Rect, pal render.Palette, facts domain.Facts) {
	if a.drawHostedModal(r, pal) {
		return
	}
	curOverlay := a.ui.currentOverlay()
	switch curOverlay {
	case overlayCopyMode:
		a.drawCopyMode(r, pal)
		return
	case overlayAbout:
		a.drawAboutModal(r, pal)
		return
	}
	frame := a.chrome.openModalFrame(r, pal)
	x, iw := frame.innerX(), frame.innerW()
	startMode := a.pickerConfig("picker." + string(curOverlay)).StartMode()

	switch curOverlay {
	case overlayPalette, overlayActions:
		isActions := curOverlay == overlayActions
		title := "Command Palette — All Actions (:)"
		if isActions {
			title = "Contextual Actions — This Record · This Page · Global (;)"
			if !a.ui.settingBool("ui.actions_show_global", true) {
				title = "Contextual Actions — This Record · This Page (;)"
			}
			if dot, ok := a.dots.Focused(); ok {
				title = "Contextual Actions · " + dot.Label + " (;)"
			}
		}
		entries := a.overlayActionItems(facts)
		cur := clampIdx(a.ui.overlayIndex(), len(entries))
		totalActions := len(a.catalog.All())
		if isActions && strings.TrimSpace(a.ui.overlayBuffer().String()) == "" {
			totalActions = len(entries)
		} else if isActions {
			totalActions = -1
		}
		frame.drawTitle(title, 14)
		snap := newPageSnapshot(a)
		a.chrome.drawModalFilterBar(x, frame.cursorY(), iw, "INSERT", a.ui.isOverlayInsert(), a.ui.overlayBuffer(), len(entries), totalActions, picker.FilterModeKey(snap, a.ui.isOverlayInsert()), pal)
		if len(entries) > 0 && a.ui.settingBool("ui.command_target", true) {
			a.drawCommandTarget(x, frame.cursorY()+1, iw, entries[cur].spec, pal)
		}
		frame.advance(2)

		previewH := frame.previewHeight(len(entries), 15, 4)
		maxRows := frame.bodyRows(previewH)
		keysFirst := a.ui.settingBool("ui.command_keys_first", true)
		match := a.search.paletteMatcher()
		showScopes := a.ui.settingBool("ui.actions_group_by_scope", true) && iw >= 56 && (isActions || a.ui.settingBool("ui.palette_contextual", false))
		recHdr := a.focusedRecordScopeHeader(pal)
		start, _ := a.ui.settleOverlayScroll(cur, len(entries), maxRows, a.ui.scrolloff())
		frame.drawScopedRows(start, len(entries), cur, maxRows, showScopes, recHdr, func(i int) keymap.Scope { return entries[i].scope }, func(i, rowX, rowW, y int, bg vt.Color) {
			entry := entries[i]
			sp := entry.spec
			idW := min(26, max(16, rowW/4))
			keyW := 12
			if showScopes {
				keyW = 10
			}
			titleW := max(rowW-idW-keyW-2, 8)
			if keysFirst {
				a.screen.DrawTruncated(rowX, y, keyW-1, entry.key, pal.Amber, bg, vt.AttrBold)
				a.chrome.drawFound(rowX+keyW, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
				a.chrome.drawFound(rowX+rowW-idW, y, idW, sp.ID, pal.Muted, bg, 0, match, pal)
			} else {
				a.chrome.drawFound(rowX, y, idW, sp.ID, pal.Cyan, bg, vt.AttrBold, match, pal)
				a.chrome.drawFound(rowX+idW+1, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
				a.screen.DrawTruncated(rowX+rowW-keyW, y, keyW, entry.key, pal.Amber, bg, 0)
			}
		})
		if previewH > 0 {
			entry := entries[cur]
			sp := entry.spec
			head := sp.ID
			if lbl := keymap.ScopeLabel(entry.scope); lbl != "" && (isActions || showScopes) {
				head += " · " + lbl
			} else if sp.Mode != "" {
				head += " · " + sp.Mode
			}
			if entry.key != "" {
				head += " · key " + entry.key
			}
			plines := render.Wrap(sp.Title, iw)
			if sp.Description != "" {
				plines = append(plines, render.Wrap(sp.Description, iw)...)
			}
			frame.drawPreview(previewH, head, plines)
		}
		if a.ui.isOverlayInsert() {
			frame.drawFooter(picker.StartLabel(startMode, true) + page.FormatKeyHint(snap, " · ",
				page.KeyHint{Key: "↑↓/ctrl+n/p", Label: "move"},
				page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode (fuzzy/substr/regex/exact/facet)"},
				page.KeyHint{Key: "enter/esc", Label: "normal, then enter run"},
			))
		} else {
			frame.drawFooter(picker.StartLabel(startMode, false) + page.FormatKeyHint(snap, " · ",
				page.KeyHint{Action: "picker.toggle_noun_view", Mode: "picker", Label: "by noun"},
				page.KeyHint{Key: "j/k/gg/G", Label: "move"},
				page.KeyHint{Key: "i or /", Label: "filter"},
				page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "picker", Label: "mode"},
				page.KeyHint{Key: "enter", Label: "run"},
				page.KeyHint{Key: "esc", Label: "close"},
			))
		}

	case overlayHelp:
		facts.MajorMode = a.ui.currentMajorMode()
		frame.drawTitle("Contextual Help — This Record · This Page · Global (?) · alt+k mark", 14)
		recLbl := "none"
		if rec, ok := a.focusedRecord(); ok {
			recLbl = rec.Kind
			if title := rec.Title(); title != rec.ID {
				recLbl += " · " + render.Truncate(title, 24)
			}
		}
		frame.drawSubtitle(fmt.Sprintf("Page: %s/%s · Record: %s · Major: %s · Minor: %s", facts.Page, a.focusSection(facts, false), recLbl, facts.MajorMode, cmp.Or(strings.Join(facts.MinorModes, ", "), "none")), pal.Emerald)
		frame.advance(1)
		entries := a.helpEntries(facts)
		cur := clampIdx(a.ui.overlayIndex(), len(entries))
		previewH := frame.previewHeight(len(entries), 15, 3)
		maxRows := frame.bodyRows(previewH)
		showScopes := iw >= 56
		recHdr := a.focusedRecordScopeHeader(pal)
		start, _ := a.ui.settleOverlayScroll(cur, len(entries), maxRows, a.ui.scrolloff())
		frame.drawScopedRows(start, len(entries), cur, maxRows, showScopes, recHdr, func(i int) keymap.Scope { return entries[i].scope }, func(i, rowX, rowW, y int, bg vt.Color) {
			b := entries[i].binding
			keyW := 10
			actW := min(24, max(16, rowW/3))
			lblW := max(rowW-keyW-actW-2, 8)
			a.screen.DrawTruncated(rowX, y, keyW-1, b.Key, pal.Amber, bg, vt.AttrBold)
			a.screen.DrawTruncated(rowX+keyW, y, actW, b.Action, pal.Cyan, bg, 0)
			a.screen.DrawTruncated(rowX+keyW+actW+1, y, lblW, fmt.Sprintf("[%s] %s", b.Mode, a.bindingLabel(b)), pal.TextDim, bg, 0)
		})
		if previewH > 0 {
			entry := entries[cur]
			b := entry.binding
			head := fmt.Sprintf("%s  ·  %s  ·  %s  ·  [%s]", b.Key, b.Action, keymap.ScopeLabel(entry.scope), b.Mode)
			desc := a.bindingLabel(b)
			if sp, ok := a.catalog.Get(b.Action); ok && sp.Description != "" {
				desc = sp.Title + " — " + sp.Description
			}
			frame.drawPreview(previewH, head, render.Wrap(desc, iw))
		}
		frame.drawFooter(picker.StartLabel(startMode, false) + "tab by noun · j/k/gg/G/ctrl+d/u scroll · esc close")
	}
	a.drawPrefix(frame.rect(), pal)
}

// drawPrefix shows a count, chord, register prefix, or ctrl+x insert sub-mode over the footer of a modal.
func (a *App) drawPrefix(box render.Rect, pal render.Palette) {
	pending := a.keymap.Pending()
	regBadge, trigBadge := "", ""
	if a.regs != nil {
		regBadge = a.regs.badgeText()
	}
	if a.triggers != nil {
		trigBadge = a.triggers.badgeText()
	}
	cnt := a.ui.currentVimCount()
	if cnt == 0 && pending == "" && regBadge == "" && trigBadge == "" {
		return
	}
	x, y, maxX := box.X+2, box.Y+box.H-2, box.X+box.W-1
	a.screen.FillRect(render.Rect{X: x, Y: y, W: box.W - 4, H: 1}, ' ', pal.Text, pal.Surface, 0)
	if cnt > 0 {
		x = a.screen.DrawBadge(x, y, maxX, fmt.Sprintf("COUNT: %d", cnt), pal.Bg, pal.Cyan, true) + 1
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
	curOverlay := a.ui.currentOverlay()
	switch curOverlay {
	case overlayTasks, overlayChecklist:
		a.hostedModalKey(curOverlay, k.Name, a.ui.dialogMode())
		return
	case overlayHelp:
		if modalTrapKey(k, false, nil, func() { a.ui.setOverlay(overlayNone) }) {
			return
		}
		if k.Name == "q" || k.Name == "?" {
			a.ui.setOverlay(overlayNone)
		}
	case overlayPalette, overlayActions:
		if modalTrapKey(k, a.ui.isOverlayInsert(), func() { a.ui.setOverlayInsert(false) }, a.ui.closeToOverlayUnder) {
			return
		}
		facts := a.currentFacts()
		items := a.overlayActionsList(facts)
		if k.Name == "enter" {
			if len(items) > 0 {
				chosen := items[clampIdx(a.ui.overlayIndex(), len(items))]
				useDot := curOverlay == overlayActions && a.dots.HasFocus()
				under := a.ui.takeOverlayUnder()
				nextOverlay := under
				if strings.HasPrefix(chosen.ID, "ui.page.") || strings.HasPrefix(chosen.ID, "ui.nav.") || chosen.ID == "ui.tasks.modal" || chosen.ID == "ui.today.modal" || chosen.ID == "checklist.new_modal" {
					nextOverlay = overlayNone
				}
				a.ui.setOverlay(nextOverlay)
				defer a.ui.leaveModalOnPageChange(nextOverlay, a.ui.currentPage())
				if useDot {
					target, ok := a.dotActionTarget()
					if !ok {
						a.ui.setStatus("Dot target no longer exists", true)
						return
					}
					a.paletteActionForTarget(chosen, target, true)
				} else {
					a.paletteAction(chosen)
				}
			}
			return
		}
		if a.ui.isOverlayInsert() {
			return
		}
		switch k.Name {
		case "i", "a", "A", "/":
			a.ui.overlayBuffer().ApplyReadline("end")
			a.ui.setOverlayInsert(true)
		case "q":
			a.ui.closeToOverlayUnder()
		}
	}
}
