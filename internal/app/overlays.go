package app

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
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

	// Active Emacs Minor Modes for this inspected element
	if len(inspFacts.MinorModes) > 0 {
		a.screen.DrawText(x, y, w, "MINOR MODES", pal.Emerald, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, w, "λ "+strings.Join(inspFacts.MinorModes, ", "), pal.Emerald, pal.Surface, 0)
		y += 2
	}

	// TOP ACTIONS from active minor modes + keymap
	a.screen.DrawText(x, y, w, "TOP ACTIONS   ; all", pal.Blue, pal.Surface, vt.AttrBold)
	y++
	bindings := a.hintBindings(inspFacts)
	shown := 0
	for _, b := range bindings {
		if shown >= 6 || y >= r.Y+r.H-8 {
			break
		}
		if !strings.HasPrefix(b.Mode, "minor.") && b.Action != "record.set" && b.Action != "record.delete" && b.Action != "project.capture" {
			continue
		}
		lbl := b.Label
		if b.Action == "project.capture" {
			lbl = addToProjectLabel(rec.Kind)
		}
		a.screen.DrawText(x, y, 7, b.Key, pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.DrawTruncated(x+7, y, w-7, lbl, pal.TextDim, pal.Surface, 0)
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
// Help describes the page plus each editing and navigation mode. Only
// picker bindings are active for input while the help overlay is open.
func (a *App) helpBindings(facts domain.Facts) []keymap.Binding {
	facts.OverlayOpen = false
	facts.OverlayKind = ""
	facts.MajorMode = a.ui.majorMode
	rows := a.keymap.ActiveBindings(facts)
	modes := map[string]bool{facts.MajorMode: true, "global": true, "": true}
	facts.OverlayOpen = true
	facts.OverlayKind = string(a.ui.overlay)
	for _, b := range a.keymap.AllBindings() {
		if modes[b.Mode] || strings.HasPrefix(b.Mode, "minor.") {
			continue
		}
		modes[b.Mode] = true
		facts.MajorMode = b.Mode
		for _, row := range a.keymap.ActiveBindings(facts) {
			if row.Mode == b.Mode {
				rows = append(rows, row)
			}
		}
	}
	return rows
}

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
		title := "Command Palette — 100% Catalog Parity (:)"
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
		showScopes := isActions && a.settingBool("ui.actions_group_by_scope", true) && iw >= 56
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
					a.screen.DrawTruncated(rowX, y, scopeW-1, strings.ToUpper(actionScopeLabel(entry.scope)), pal.Muted, bg, vt.AttrBold)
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
				a.screen.DrawTruncated(rowX, y, keyW-1, sp.DefaultKey, pal.Amber, bg, vt.AttrBold)
				a.screen.DrawTruncated(rowX+keyW, y, titleW, sp.Title, pal.Text, bg, 0)
				a.screen.DrawTruncated(rowX+rowW-idW, y, idW, sp.ID, pal.Muted, bg, 0)
			} else {
				a.screen.DrawTruncated(rowX, y, idW, sp.ID, pal.Cyan, bg, vt.AttrBold)
				a.screen.DrawTruncated(rowX+idW+1, y, titleW, sp.Title, pal.Text, bg, 0)
				a.screen.DrawTruncated(rowX+rowW-keyW, y, keyW, sp.DefaultKey, pal.Amber, bg, 0)
			}
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(entries), pal, pal.Surface)
		if previewH > 0 {
			entry := entries[cur]
			sp := entry.spec
			head := sp.ID
			if isActions && entry.scope >= 0 {
				head += " · " + actionScopeLabel(entry.scope)
			} else if sp.Mode != "" {
				head += " · " + sp.Mode
			}
			if sp.DefaultKey != "" {
				head += " · key " + sp.DefaultKey
			}
			var plines []string
			plines = append(plines, wrapMultiline(sp.Title, iw)...)
			if sp.Description != "" {
				plines = append(plines, wrapMultiline(sp.Description, iw)...)
			}
			a.drawModalPreview(x, footerY-previewH, iw, previewH, head, plines, pal)
		}
		if a.ui.overlayInsert {
			a.screen.DrawTruncated(x, footerY, iw, "↑↓/ctrl+n/p move · ctrl+r mode (fuzzy/substr/regex) · enter run · esc normal", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawTruncated(x, footerY, iw, "j/k/gg/G move · i or / filter · m/ctrl+r mode · enter run · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayHelp:
		facts.MajorMode = a.ui.majorMode
		a.screen.DrawTruncated(x, y, iw-14, "Contextual Help — Active Major & Emacs Minor Modes (?)", pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, iw, fmt.Sprintf("Page: %s · Major: %s · Minor: %s", facts.Page, facts.MajorMode, strings.Join(facts.MinorModes, ", ")), pal.Emerald, pal.Surface, 0)
		y += 2
		bindings := a.helpBindings(facts)
		cur := clampIdx(a.ui.overlayIdx, len(bindings))
		previewH := 0
		if box.H >= 15 && len(bindings) > 0 {
			previewH = 3
		}
		maxRows := max(1, footerY-y-previewH)
		start, _ := a.ui.settleOverlayScroll(cur, len(bindings), maxRows, a.scrolloff())
		rendered := 0
		for i := start; i < len(bindings) && i < start+maxRows; i++ {
			b := bindings[i]
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			a.screen.DrawText(x+1, y, 12, b.Key, pal.Amber, bg, vt.AttrBold)
			a.screen.DrawTruncated(x+14, y, 26, b.Action, pal.Cyan, bg, 0)
			a.screen.DrawTruncated(x+41, y, max(iw-42, 8), fmt.Sprintf("[%s] %s", b.Mode, b.Label), pal.TextDim, bg, 0)
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(bindings), pal, pal.Surface)
		if previewH > 0 {
			b := bindings[cur]
			head := fmt.Sprintf("%s  ·  %s  ·  [%s]", b.Key, b.Action, b.Mode)
			desc := b.Label
			if sp, ok := a.catalog.Get(b.Action); ok && sp.Description != "" {
				desc = sp.Title + " — " + sp.Description
			}
			a.drawModalPreview(x, footerY-previewH, iw, previewH, head, wrapMultiline(desc, iw), pal)
		}
		a.screen.DrawTruncated(x, footerY, iw, "j/k/gg/G/ctrl+d/u scroll · esc close", pal.Muted, pal.Surface, 0)
	}
	a.drawPrefix(box, pal)
}

// drawPrefix shows a count or a chord that is being typed, over the footer of a modal.
func (a *App) drawPrefix(box render.Rect, pal render.Palette) {
	pending := a.keymap.Pending()
	if a.ui.vimCount == 0 && pending == "" {
		return
	}
	x, y, maxX := box.X+2, box.Y+box.H-2, box.X+box.W-1
	a.screen.FillRect(render.Rect{X: x, Y: y, W: box.W - 4, H: 1}, ' ', pal.Text, pal.Surface, 0)
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, maxX, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 1
	}
	if pending != "" {
		a.screen.DrawBadge(x, y, maxX, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true)
	}
}

const (
	actionScopeNoun   = 0
	actionScopePage   = 1
	actionScopeGlobal = 2
)

func actionScopeLabel(scope int) string {
	switch scope {
	case actionScopeNoun:
		return "this noun"
	case actionScopePage:
		return "this page"
	case actionScopeGlobal:
		return "global"
	default:
		return ""
	}
}

type overlayActionItem struct {
	spec  catalog.ActionSpec
	scope int
}

// isPageScopedWhen reports whether a When expression constrains the active page or work tab.
func isPageScopedWhen(expr string) bool {
	for _, branch := range strings.Split(expr, "||") {
		for _, clause := range strings.Split(branch, "&&") {
			c := strings.TrimSpace(clause)
			if strings.HasPrefix(c, "page==") || strings.HasPrefix(c, "workTab==") {
				return true
			}
		}
	}
	return false
}

func (a *App) overlayActionItems(facts domain.Facts) []overlayActionItem {
	allSpecs := a.dispatcher.AllActionSpecs(context.Background())
	query := a.ui.overlayBuf.String()
	if a.ui.overlay != overlayActions {
		filtered := filterActionsWithMode(allSpecs, a.filterModeFor("*"), query)
		out := make([]overlayActionItem, len(filtered))
		for i, sp := range filtered {
			out[i] = overlayActionItem{spec: sp, scope: -1}
		}
		return out
	}

	evalFacts := facts
	ownModes := slices.Clone(facts.MinorModes)
	var parentModes [][]string
	if dot, ok := a.ui.dots.Focused(); ok {
		ownModes = a.minorModes(dot.Kind, true)
		evalFacts.FocusedKind = dot.Kind
		evalFacts.HasFocus = true
	} else if rec, ok := a.focusedRecord(); ok {
		for _, parent := range a.parentsOf(rec) {
			if pm := a.minorModes(parent.Kind, true); len(pm) > 0 {
				parentModes = append(parentModes, pm)
			}
		}
	}

	showGlobal := a.settingBool("ui.actions_show_global", true)
	groupByScope := a.settingBool("ui.actions_group_by_scope", true)

	if !groupByScope {
		allModes := slices.Clone(ownModes)
		for _, pm := range parentModes {
			allModes = append(allModes, pm...)
		}
		facts.MinorModes = allModes
		filtered := filterActionsWithMode(allSpecs, a.filterModeFor("*"), query)
		var out []overlayActionItem
		for _, sp := range filtered {
			if facts.HasMinorMode(sp.Mode) {
				out = append(out, overlayActionItem{spec: sp, scope: actionScopeNoun})
			} else if sp.Mode == "normal" {
				if isPageScopedWhen(sp.When) {
					if keymap.EvalWhen(sp.When, evalFacts) {
						out = append(out, overlayActionItem{spec: sp, scope: actionScopePage})
					}
				} else if showGlobal {
					out = append(out, overlayActionItem{spec: sp, scope: actionScopeGlobal})
				}
			}
		}
		return out
	}

	type ranked struct {
		item    overlayActionItem
		subrank int
		bound   bool
	}
	var candidates []ranked
	for _, sp := range allSpecs {
		if slices.Contains(ownModes, sp.Mode) {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: actionScopeNoun},
				subrank: 0,
				bound:   strings.TrimSpace(sp.DefaultKey) != "",
			})
			continue
		}
		if idx := slices.IndexFunc(parentModes, func(pm []string) bool { return slices.Contains(pm, sp.Mode) }); idx >= 0 {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: actionScopeNoun},
				subrank: 1 + idx,
				bound:   strings.TrimSpace(sp.DefaultKey) != "",
			})
			continue
		}
		if sp.Mode != "normal" {
			continue
		}
		if sp.When != "" && !keymap.EvalWhen(sp.When, evalFacts) {
			continue
		}
		if isPageScopedWhen(sp.When) {
			candidates = append(candidates, ranked{
				item:  overlayActionItem{spec: sp, scope: actionScopePage},
				bound: strings.TrimSpace(sp.DefaultKey) != "",
			})
			continue
		}
		if showGlobal {
			candidates = append(candidates, ranked{
				item:  overlayActionItem{spec: sp, scope: actionScopeGlobal},
				bound: strings.TrimSpace(sp.DefaultKey) != "",
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].item.scope != candidates[j].item.scope {
			return candidates[i].item.scope < candidates[j].item.scope
		}
		if candidates[i].subrank != candidates[j].subrank {
			return candidates[i].subrank < candidates[j].subrank
		}
		if candidates[i].bound != candidates[j].bound {
			return candidates[i].bound
		}
		return false
	})

	orderedSpecs := make([]catalog.ActionSpec, len(candidates))
	scopeByID := make(map[string]int, len(candidates))
	for i, c := range candidates {
		orderedSpecs[i] = c.item.spec
		scopeByID[c.item.spec.ID] = c.item.scope
	}

	matched := filterActionsWithMode(orderedSpecs, a.filterModeFor("*"), query)
	out := make([]overlayActionItem, len(matched))
	for i, sp := range matched {
		out[i] = overlayActionItem{spec: sp, scope: scopeByID[sp.ID]}
	}
	return out
}

func (a *App) overlayActionsList(facts domain.Facts) []catalog.ActionSpec {
	items := a.overlayActionItems(facts)
	out := make([]catalog.ActionSpec, len(items))
	for i, it := range items {
		out[i] = it.spec
	}
	return out
}

func fuzzySubseq(hay, needle string) bool {
	_, ok := domain.FuzzySubseq(hay, needle)
	return ok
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
			a.ui.overlay = overlayNone
			return
		}
		if k.Name == "enter" {
			if len(items) > 0 {
				chosen := items[clampIdx(a.ui.overlayIdx, len(items))]
				useDot := a.ui.overlay == overlayActions && a.ui.dots.HasFocus()
				a.ui.overlay = overlayNone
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
			a.ui.overlay = overlayNone
		}
	}
}
