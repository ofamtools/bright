package app

import (
	"fmt"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/textedit"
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
		if ok {
			hdr += " › " + rec.Kind
		}
		a.screen.DrawTruncated(x, y, w, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		y += 2
	}

	if !ok {
		msg := "No focused item"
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
	bindings := a.keymap.ActiveBindings(inspFacts)
	shown := 0
	for _, b := range bindings {
		if shown >= 6 || y >= r.Y+r.H-8 {
			break
		}
		if !strings.HasPrefix(b.Mode, "minor.") && b.Action != "record.set" && b.Action != "record.delete" {
			continue
		}
		a.screen.DrawText(x, y, 7, b.Key, pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.DrawTruncated(x+7, y, w-7, b.Label, pal.TextDim, pal.Surface, 0)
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
func wrapMultiline(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		var cur []rune
		flush := func() {
			out = append(out, string(cur))
			cur = cur[:0]
		}
		for _, word := range strings.Fields(para) {
			wr := []rune(word)
			if len(cur) > 0 && len(cur)+1+len(wr) <= width {
				cur = append(cur, ' ')
				cur = append(cur, wr...)
				continue
			}
			if len(cur) > 0 {
				flush()
			}
			for len(wr) > width {
				out = append(out, string(wr[:width]))
				wr = wr[width:]
			}
			cur = append(cur, wr...)
		}
		if len(cur) > 0 {
			flush()
		}
	}
	return out
}

// windowLine slices a single-line input buffer around its cursor so long queries
// scroll smoothly horizontally instead of hiding characters past width.
func windowLine(text string, cursor, width int) (string, int) {
	if width < 2 {
		return "", 0
	}
	runes := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	if len(runes) < width {
		return string(runes), cursor
	}
	start := 0
	if cursor >= width-1 {
		start = cursor - (width - 2)
	}
	if start+width > len(runes)+1 {
		start = max(0, len(runes)+1-width)
	}
	end := min(len(runes), start+width)
	return string(runes[start:end]), cursor - start
}

// drawModalPreview draws a separated wrapped detail pane at the bottom of a modal
// so the focused item's full text, detail, or description is always viewable.
func (a *App) drawModalPreview(x, y, w, h int, heading string, lines []string, pal render.Palette) {
	if h < 2 || w < 10 {
		return
	}
	a.screen.DrawHLine(x, y, w, pal.Border, pal.Surface)
	if heading != "" {
		a.screen.DrawTruncated(x+1, y, max(w-2, 4), " "+heading+" ", pal.Blue, pal.Surface, vt.AttrBold)
	}
	avail := h - 1
	for i := 0; i < avail && i < len(lines); i++ {
		fg := pal.TextDim
		var attrs vt.Attr
		if i == 0 {
			fg = pal.Text
			attrs = vt.AttrBold
		}
		line := lines[i]
		if i == avail-1 && len(lines) > avail {
			more := fmt.Sprintf(" (+%d more lines)", len(lines)-avail)
			line = truncateTitle(line, max(w-len(more), 4)) + more
		}
		a.screen.DrawTruncated(x, y+1+i, w, line, fg, pal.Surface, attrs)
	}
}

func (a *App) inputDialogContextLines(d *inputDialog, width int) []string {
	if d == nil {
		return nil
	}
	var lines []string
	lines = append(lines, wrapMultiline(d.title, width)...)
	if strings.TrimSpace(d.body) != "" {
		lines = append(lines, "")
		lines = append(lines, wrapMultiline(d.body, width)...)
	}
	if strings.TrimSpace(d.hint) != "" {
		lines = append(lines, wrapMultiline(d.hint, width)...)
	}
	return lines
}

func (a *App) drawOverlay(r render.Rect, pal render.Palette, facts domain.Facts) {
	switch a.ui.overlay {
	case overlayCopyMode:
		a.drawCopyMode(r, pal)
		return
	case overlayCard:
		a.drawCardModal(r, pal)
		return
	case overlaySummary:
		a.drawSummaryModal(r, pal)
		return
	case overlayToday:
		a.drawTodayModal(r, pal)
		return
	case overlayAbout:
		a.drawAboutModal(r, pal)
		return
	}
	box := a.modalBox(r)
	a.ui.overlayRect = box
	borderCol := pal.Focus
	if a.ui.overlay == overlayConfirm && a.ui.confirm != nil {
		if a.ui.confirm.hardDanger {
			borderCol = pal.Rose
		} else {
			borderCol = pal.Amber
		}
	}
	a.screen.DrawBox(box, borderCol, pal.Surface, true)
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	switch a.ui.overlay {
	case overlayForm:
		a.drawStructuredForm(box, pal)
		return
	case overlayConfirm:
		a.drawConfirmOverlay(box, pal)
		return
	case overlayTasks:
		a.drawTasksModal(box, pal)
		return
	case overlayInput:
		if a.ui.dialog == nil {
			return
		}
		d := a.ui.dialog
		titleLines := wrapMultiline(d.title, iw)
		bodyLines := wrapMultiline(d.body, iw)
		hintLines := wrapMultiline(d.hint, iw)

		type ctxLine struct {
			text  string
			color vt.Color
			attrs vt.Attr
		}
		var ctx []ctxLine
		for _, l := range titleLines {
			ctx = append(ctx, ctxLine{text: l, color: pal.Accent, attrs: vt.AttrBold})
		}
		if len(bodyLines) > 0 {
			ctx = append(ctx, ctxLine{})
			for _, l := range bodyLines {
				ctx = append(ctx, ctxLine{text: l, color: pal.Text})
			}
		}
		if len(hintLines) > 0 {
			for _, l := range hintLines {
				ctx = append(ctx, ctxLine{text: l, color: pal.Muted, attrs: vt.AttrItalic})
			}
		}

		// Reserve space for divider(1) + editor mode bar(1) + minimum 4 editor lines + footer(1)
		innerTotalH := max(1, footerY-y)
		maxCtxH := max(2, min(len(ctx), max(innerTotalH-6, innerTotalH*45/100)))
		maxScroll := max(0, len(ctx)-maxCtxH)
		d.bodyScroll = max(0, min(d.bodyScroll, maxScroll))
		for i := 0; i < maxCtxH && d.bodyScroll+i < len(ctx); i++ {
			cl := ctx[d.bodyScroll+i]
			if cl.text != "" {
				a.screen.DrawText(x, y, iw, cl.text, cl.color, pal.Surface, cl.attrs)
			}
			y++
		}
		if len(ctx) > maxCtxH {
			badge := fmt.Sprintf("info %d-%d/%d", d.bodyScroll+1, min(len(ctx), d.bodyScroll+maxCtxH), len(ctx))
			a.screen.DrawText(x+max(0, iw-len(badge)), box.Y+1, len(badge), badge, pal.Amber, pal.Surface, vt.AttrBold)
		}

		a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y++

		// Multi-line wrapped input editor filling the rest of the modal
		modeTag := "NORMAL"
		tagBG, tagFG := pal.SurfaceHi, pal.Cyan
		if a.ui.overlayInsert {
			modeTag = "INSERT"
			tagBG, tagFG = pal.Emerald, pal.Bg
		}
		tx := a.screen.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1
		inputText := d.buf.String()
		editorW := max(iw-2, 12)
		wrapped, curRow, curCol := wrapComposerText(inputText, d.buf.Cursor(), editorW)
		meta := fmt.Sprintf("%d chars · %d lines", len([]rune(inputText)), len(wrapped))
		a.screen.DrawTruncated(tx, y, max(x+iw-tx, 0), meta, pal.Muted, pal.Surface, 0)
		y++

		editorH := max(1, footerY-y)
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: editorH}, ' ', pal.Text, pal.Bg, 0)
		scrollRow := 0
		if curRow >= editorH {
			scrollRow = curRow - editorH + 1
		}
		if inputText == "" {
			a.screen.DrawTruncated(x+1, y, editorW, "type your response… (alt+enter newline)", pal.Muted, pal.Bg, vt.AttrItalic)
			if a.ui.overlayInsert {
				a.screen.SetCursor(x+1, y, true)
			}
		} else {
			for row := 0; row < editorH; row++ {
				idx := scrollRow + row
				if idx >= len(wrapped) {
					break
				}
				a.screen.DrawText(x+1, y+row, editorW, wrapped[idx], pal.Text, pal.Bg, 0)
			}
			if a.ui.overlayInsert {
				a.screen.SetCursor(x+1+min(curCol, editorW-1), y+(curRow-scrollRow), true)
			}
		}
		if len(wrapped) > editorH {
			badge := fmt.Sprintf("L%d-%d/%d", scrollRow+1, min(len(wrapped), scrollRow+editorH), len(wrapped))
			a.screen.DrawText(x+max(0, iw-len(badge)), y-1, len(badge), badge, pal.Cyan, pal.Surface, 0)
		}

		if a.ui.overlayInsert {
			a.screen.DrawTruncated(x, footerY, iw, "enter confirm · alt+enter newline · esc normal · Readline (ctrl+a/e/w/u/k/y)", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawTruncated(x, footerY, iw, "j/k scroll info · h/l/w/b/0/$ Vim motions · i/a insert · enter confirm · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayPalette, overlayActions:
		title := "Command Palette — 100% Catalog Parity (:)"
		if a.ui.overlay == overlayActions {
			title = "Contextual Minor-Mode Actions (;)"
			if dot, ok := a.ui.dots.Focused(); ok {
				title = "Contextual Actions · " + dot.Label + " (;)"
			}
		}
		items := a.overlayActionsList(facts)
		cur := clampIdx(a.ui.overlayIdx, len(items))
		a.screen.DrawTruncated(x, y, iw-14, title, pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.drawModalFilterBar(x, y, iw, "INSERT", a.ui.overlayInsert, a.ui.overlayBuf, pal)
		y += 2

		previewH := 0
		if box.H >= 15 && len(items) > 0 {
			previewH = 4
		}
		maxRows := max(1, footerY-y-previewH)
		start := 0
		if cur >= maxRows {
			start = cur - maxRows + 1
		}
		rendered := 0
		for i := start; i < len(items) && i < start+maxRows; i++ {
			sp := items[i]
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			idW := min(26, max(16, iw/4))
			keyW := 12
			a.screen.DrawTruncated(x+1, y, idW, sp.ID, pal.Cyan, bg, vt.AttrBold)
			a.screen.DrawTruncated(x+idW+2, y, max(iw-idW-keyW-3, 8), sp.Title, pal.Text, bg, 0)
			a.screen.DrawTruncated(x+iw-keyW, y, keyW, sp.DefaultKey, pal.Amber, bg, 0)
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(items), pal, pal.Surface)
		if previewH > 0 {
			sp := items[cur]
			head := sp.ID
			if sp.Mode != "" {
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

	case overlayPicker:
		if a.ui.picker == nil {
			return
		}
		filtered := a.filteredPickerItems()
		title := fmt.Sprintf("%s  (%d / %d)", a.ui.picker.title, len(filtered), len(a.ui.picker.items))
		titleLines := wrapMultiline(title, max(iw-14, 16))
		if len(titleLines) > 2 {
			titleLines = titleLines[:2]
		}
		for _, tl := range titleLines {
			a.screen.DrawText(x, y, iw, tl, pal.Accent, pal.Surface, vt.AttrBold)
			y++
		}
		a.drawModalFilterBar(x, y, iw, "INSERT", a.ui.overlayInsert, a.ui.overlayBuf, pal)
		y += 2

		cur := clampIdx(a.ui.overlayIdx, len(filtered))
		previewH := 0
		if box.H >= 15 && len(filtered) > 0 {
			previewH = 4
		}
		maxRows := max(1, footerY-y-previewH)
		start := 0
		if cur >= maxRows {
			start = cur - maxRows + 1
		}
		if len(filtered) == 0 {
			msg := "No matching items."
			if a.ui.picker != nil && len(a.ui.picker.createKinds) > 0 {
				msg = createEmptyHint(msg, a.ui.picker.createKinds, a.ui.overlayBuf.String())
			}
			a.screen.DrawTruncated(x+1, y, iw-2, msg, pal.Muted, pal.Surface, vt.AttrItalic)
		}
		rendered := 0
		for i := start; i < len(filtered) && i < start+maxRows; i++ {
			it := filtered[i]
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			col := pal.SemanticColor(it.color)
			lx := x + 2
			if it.badge != "" {
				lx = a.screen.DrawText(lx, y, 16, it.badge+" ", col, bg, vt.AttrBold)
			}
			detailW := 0
			if it.detail != "" {
				detailW = min(36, iw/3)
			}
			lblW := max(iw-(lx-x)-detailW-1, 10)
			a.screen.DrawTruncated(lx, y, lblW, it.label, pal.Text, bg, vt.AttrBold)
			if detailW > 0 {
				a.screen.DrawTruncated(x+iw-detailW, y, detailW, it.detail, pal.Muted, bg, 0)
			}
			y++
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(filtered), pal, pal.Surface)
		if previewH > 0 {
			it := filtered[cur]
			head := "SELECTED"
			if it.badge != "" {
				head = it.badge
			}
			var plines []string
			plines = append(plines, wrapMultiline(it.label, iw)...)
			if it.detail != "" {
				plines = append(plines, wrapMultiline(it.detail, iw)...)
			}
			a.drawModalPreview(x, footerY-previewH, iw, previewH, head, plines, pal)
		}
		if a.ui.overlayInsert {
			footer := "type filter · ctrl+r mode (fuzzy/substr/regex) · ↑↓/ctrl+n/p · enter select · esc normal"
			if a.ui.picker != nil && (a.ui.picker.canDrill || a.ui.picker.parent != nil) {
				footer = "type filter · ctrl+r mode · ↑↓/ctrl+n/p · enter open · esc normal (h/l nav)"
			}
			if a.ui.picker != nil {
				footer += createFooterSuffix(a.ui.picker.createKinds, true)
			}
			a.screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
		} else {
			footer := "j/k/gg/G move · i or / filter · m/ctrl+r mode · enter select · esc close"
			if a.ui.picker != nil {
				switch {
				case a.ui.picker.canDrill && a.ui.picker.parent != nil:
					footer = "j/k move · l/enter open · h back · i or / filter · m mode · esc close"
				case a.ui.picker.canDrill:
					footer = "j/k move · l/enter open · i or / filter · m mode · esc close"
				case a.ui.picker.parent != nil:
					footer = "j/k move · enter select · h back · i or / filter · m mode · esc close"
				}
				footer += createFooterSuffix(a.ui.picker.createKinds, false)
			}
			a.screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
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
		start := 0
		if cur >= maxRows {
			start = cur - maxRows + 1
		}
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
	if a.ui.vimCount > 0 || a.keymap.Pending() != "" {
		a.screen.FillRect(render.Rect{X: x, Y: box.Y + box.H - 2, W: iw, H: 1}, ' ', pal.Text, pal.Surface, 0)
		if a.ui.vimCount > 0 {
			x = a.screen.DrawBadge(x, box.Y+box.H-2, box.X+box.W-1, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 1
		}
		if pending := a.keymap.Pending(); pending != "" {
			a.screen.DrawBadge(x, box.Y+box.H-2, box.X+box.W-1, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true)
		}
	}
}

func (a *App) overlayActionsList(facts domain.Facts) []catalog.ActionSpec {
	all := filterActionsWithMode(a.catalog.All(), a.activeModalFilterMode(), a.ui.overlayBuf.String())
	if a.ui.overlay != overlayActions {
		return all
	}
	if dot, ok := a.ui.dots.Focused(); ok {
		facts.MinorModes = a.minorModes(dot.Kind, true)
	}
	var filtered []catalog.ActionSpec
	for _, sp := range all {
		if facts.HasMinorMode(sp.Mode) || sp.Mode == "normal" {
			filtered = append(filtered, sp)
		}
	}
	return filtered
}

func (a *App) openPicker(title, hint string, items []pickerItem, onSelect func(pickerItem)) {
	a.ui.overlay = overlayPicker
	a.ui.overlayInsert = true
	a.ui.overlayBuf.Clear()
	a.ui.overlayIdx = 0
	a.ui.picker = &pickerDialog{
		title:    title,
		hint:     hint,
		items:    items,
		onSelect: onSelect,
	}
}

func (a *App) openDrillPicker(title, hint string, items []pickerItem, onDrill func(pickerItem)) {
	a.openPicker(title, hint, items, onDrill)
	if a.ui.picker != nil {
		a.ui.picker.canDrill = true
	}
}

func (a *App) pushPicker(title, hint string, items []pickerItem, canDrill bool, keepInsert bool, onSelect func(pickerItem)) {
	parent := a.ui.picker
	parentQ := a.ui.overlayBuf.String()
	parentIx := a.ui.overlayIdx
	nested := false
	if parent != nil {
		nested = parent.nested
	}
	a.ui.overlay = overlayPicker
	a.ui.overlayInsert = keepInsert
	a.ui.overlayBuf.Clear()
	a.ui.overlayIdx = 0
	a.ui.picker = &pickerDialog{
		title:    title,
		hint:     hint,
		items:    items,
		onSelect: onSelect,
		nested:   nested,
		parent:   parent,
		parentQ:  parentQ,
		parentIx: parentIx,
		canDrill: canDrill,
	}
}

func (a *App) drillPicker(keepInsert bool) bool {
	if a.ui.overlay != overlayPicker || a.ui.picker == nil || !a.ui.picker.canDrill {
		return false
	}
	items := a.filteredPickerItems()
	if len(items) == 0 {
		return false
	}
	chosen := items[clampIdx(a.ui.overlayIdx, len(items))]
	prev := a.ui.picker
	fn := prev.onSelect
	if fn == nil {
		return false
	}
	a.ui.overlayInsert = keepInsert
	fn(chosen)
	if a.ui.overlay == overlayPicker && a.ui.picker != nil && a.ui.picker != prev {
		a.ui.overlayInsert = keepInsert
	}
	return true
}

func (a *App) popPicker() bool {
	if a.ui.overlay != overlayPicker || a.ui.picker == nil || a.ui.picker.parent == nil {
		return false
	}
	cur := a.ui.picker
	a.ui.picker = cur.parent
	a.ui.overlayBuf.Set(cur.parentQ)
	a.ui.overlayBuf.ClampNormal()
	a.ui.overlayIdx = clampIdx(cur.parentIx, len(a.filteredPickerItems()))
	a.ui.overlayInsert = false
	return true
}

func (a *App) filteredPickerItems() []pickerItem {
	if a.ui.picker == nil {
		return nil
	}
	return filterPickerItemsWithMode(a.ui.picker.items, a.activeModalFilterMode(), a.ui.overlayBuf.String())
}

func fuzzySubseq(hay, needle string) bool {
	_, ok := domain.FuzzySubseq(hay, needle)
	return ok
}

func (a *App) openInputDialog(title, hint, initial string, onSubmit func(string)) {
	a.openInputDialogWithContext(title, "", hint, initial, onSubmit)
}

func (a *App) openInputDialogWithContext(title, body, hint, initial string, onSubmit func(string)) {
	if initial == "" && a.ui.overlayDrafts != nil {
		if saved := a.ui.overlayDrafts[title]; saved != "" {
			initial = saved
		}
	}
	a.ui.overlay = overlayInput
	a.ui.overlayInsert = true
	a.ui.dialog = &inputDialog{
		title:    title,
		body:     body,
		hint:     hint,
		buf:      textedit.New(initial),
		onSubmit: onSubmit,
	}
}

func (a *App) saveOverlayInputDraft() {
	if a.ui.dialog == nil {
		return
	}
	text := strings.TrimSpace(a.ui.dialog.buf.String())
	if text == "" {
		return
	}
	if a.ui.overlayDrafts == nil {
		a.ui.overlayDrafts = map[string]string{}
	}
	a.ui.overlayDrafts[a.ui.dialog.title] = a.ui.dialog.buf.String()
	a.recordPromptHistory(text)
	a.saveComposerDraft()
}

func (a *App) handleOverlayKey(k keymap.Key) {
	switch a.ui.overlay {
	case overlayForm:
		a.structuredKey(k)
		return
	case overlayConfirm:
		a.handleConfirmKey(k)
		return
	case overlayCard:
		a.handleCardModalKey(k)
		return
	case overlayTasks:
		a.handleTasksModalKey(k)
		return
	case overlayInput:
		if a.ui.dialog == nil {
			a.ui.overlay = overlayNone
			return
		}
		if k.Name == "esc" {
			if a.ui.overlayInsert {
				a.ui.overlayInsert = false
				a.ui.dialog.buf.ClampNormal()
				return
			}
			a.saveOverlayInputDraft()
			cancelFn := a.ui.dialog.onCancel
			a.ui.overlay = overlayNone
			a.ui.dialog = nil
			if cancelFn != nil {
				cancelFn()
			}
			return
		}
		if k.Name == "alt+enter" || k.Name == "shift+enter" || k.Name == "ctrl+j" {
			if a.ui.overlayInsert {
				a.ui.dialog.buf.InsertText("\n")
				return
			}
		}
		if k.Name == "enter" {
			if a.ui.pasting {
				a.ui.dialog.buf.InsertText(" ")
				return
			}
			fn := a.ui.dialog.onSubmit
			title := a.ui.dialog.title
			val := a.ui.dialog.buf.String()
			if strings.TrimSpace(val) != "" {
				a.recordPromptHistory(val)
				a.saveComposerDraft()
			}
			delete(a.ui.overlayDrafts, title)
			a.ui.overlay = overlayNone
			a.ui.dialog = nil
			if fn != nil {
				fn(val)
			}
			return
		}
		if a.ui.overlayInsert {
			return
		}
		if k.Name == "q" {
			a.saveOverlayInputDraft()
			cancelFn := a.ui.dialog.onCancel
			a.ui.overlay = overlayNone
			a.ui.dialog = nil
			if cancelFn != nil {
				cancelFn()
			}
			return
		}
		switch k.Name {
		case "i", "a", "A", "I", "C", "D", "x", "u", "w", "b", "e":
			_, a.ui.overlayInsert = a.ui.dialog.buf.HandleVimMotion(k.Name, 1)
		}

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

	case overlayPicker:
		if a.ui.picker == nil {
			a.ui.overlay = overlayNone
			return
		}
		items := a.filteredPickerItems()
		if k.Name == "esc" {
			if a.ui.overlayInsert {
				a.ui.overlayInsert = false
				a.ui.overlayBuf.ClampNormal()
				return
			}
			a.closePicker()
			return
		}
		if k.Name == "ctrl+s" || k.Name == "alt+n" {
			if a.triggerPickerCreate(a.ui.picker) {
				return
			}
		}
		if k.Name == "enter" {
			if len(items) > 0 {
				if a.ui.picker.canDrill {
					a.drillPicker(a.ui.overlayInsert)
					return
				}
				chosen := items[clampIdx(a.ui.overlayIdx, len(items))]
				fn := a.ui.picker.onSelect
				a.closePicker()
				if fn != nil {
					fn(chosen)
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
		case "n":
			a.triggerPickerCreate(a.ui.picker)
		case "q":
			a.closePicker()
		}
	}
}
