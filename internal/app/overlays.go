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

	rec, ok := a.focusedRecord()
	hdr := "INSPECTOR  " + string(a.ui.page)
	if ok {
		hdr += " › " + rec.Kind
	}
	a.screen.DrawTruncated(x, y, w, hdr, pal.Blue, pal.Surface, vt.AttrBold)
	y += 2

	if !ok {
		a.screen.DrawText(x, y, w, "No focused item", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	// Title + kind/status badge
	a.screen.DrawTruncated(x, y, w, "▸ "+rec.Title(), pal.Text, pal.Surface, vt.AttrBold)
	y++
	meta := rec.Kind
	if st := rec.StringProp("status"); st != "" {
		meta += " · " + st
	} else if st := rec.StringProp("runStatus"); st != "" {
		meta += " · " + st
	}
	a.screen.DrawTruncated(x, y, w, meta, pal.Muted, pal.Surface, 0)
	y += 2

	// Active Emacs Minor Modes for this focused element
	if len(facts.MinorModes) > 0 {
		a.screen.DrawText(x, y, w, "MINOR MODES", pal.Emerald, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, w, "λ "+strings.Join(facts.MinorModes, ", "), pal.Emerald, pal.Surface, 0)
		y += 2
	}

	// TOP ACTIONS from active minor modes + keymap
	a.screen.DrawText(x, y, w, "TOP ACTIONS   ; all", pal.Blue, pal.Surface, vt.AttrBold)
	y++
	bindings := a.keymap.ActiveBindings(facts)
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
				g := "◆"
				col := pal.Cyan
				switch art.Kind {
				case "question":
					g, col = "?", pal.Amber
				case "pr":
					g, col = "⎇", pal.Pink
				case "document":
					g, col = "▤", pal.Emerald
				case "link":
					g, col = "↗", pal.Cyan
				case "snippet":
					g, col = "⌘", pal.Violet
				}
				a.screen.DrawText(x, y, 2, g, col, pal.Surface, vt.AttrBold)
				a.screen.DrawTruncated(x+2, y, w-2, art.Title(), pal.TextDim, pal.Surface, 0)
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
		valStr := domain.FormatValue(prop.Value)
		if valStr == "" {
			valStr = "—"
		}
		a.screen.DrawTruncated(x, y, 12, prop.Name, pal.Muted, pal.Surface, 0)
		a.screen.DrawTruncated(x+13, y, w-13, valStr, pal.Text, pal.Surface, 0)
		y++
	}
}

// drawTasksDrawer renders the focusable, inline-editable Tasks outliner drawer (`T`).
func (a *App) drawTasksDrawer(r render.Rect, pal render.Palette) {
	a.screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	a.screen.DrawVLine(r.X+r.W-1, r.Y, r.H, pal.Border, pal.Surface)
	if a.ui.tasksDrawerFocus {
		for ry := r.Y; ry < r.Y+r.H; ry++ {
			a.screen.SetCell(r.X+r.W-1, ry, vt.Cell{Rune: '▐', FG: pal.Focus, BG: pal.Surface, Width: 1})
		}
	}
	x := r.X + 2
	w := r.W - 3
	y := r.Y + 1

	if a.ui.tasksDrawerFocus {
		a.screen.DrawBadge(x, y, x+w, "TASKS · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		a.screen.DrawTruncated(x, y, w, "TASKS  (ctrl+w h focus)", pal.Muted, pal.Surface, vt.AttrBold)
	}
	y++
	a.screen.DrawTruncated(x, y, w, "o/O new · enter edit · ctrl+w w", pal.Muted, pal.Surface, 0)
	y += 2

	curIdx := clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))
	for i, tk := range a.ui.cache.tasks {
		if y >= r.Y+r.H-1 {
			break
		}
		indent := (tk.IntProp("level") - 1) * 2
		if indent < 0 {
			indent = 0
		}
		selected := a.ui.tasksDrawerFocus && i == curIdx
		bg := pal.Surface
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W - 1, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		st := tk.StringProp("status")
		a.screen.DrawText(x+indent, y, 2, "◆", pal.SemanticColor(st), bg, 0)

		textX := x + indent + 2
		textW := w - indent - 2
		if a.ui.taskEditing && a.ui.taskEditID == tk.ID && a.ui.tasksDrawerFocus {
			val := a.ui.taskEditBuf.String()
			a.screen.DrawTruncated(textX, y, textW, val, pal.Emerald, bg, vt.AttrBold)
			a.screen.SetCursor(textX+min(a.ui.taskEditBuf.Cursor(), max(textW-1, 0)), y, true)
		} else {
			title := tk.StringProp("title")
			fg := pal.Text
			var attrs vt.Attr
			if title == "" {
				title = "(empty task)"
				fg = pal.Muted
				attrs = vt.AttrItalic
			} else if st == "done" {
				fg = pal.Muted
				attrs = vt.AttrDim
			}
			a.screen.DrawTruncated(textX, y, textW, title, fg, bg, attrs)
		}
		y++
	}
}

// drawOverlay renders the single reusable modal container (Palette, Actions, Help, or Input).
func (a *App) drawOverlay(r render.Rect, pal render.Palette, facts domain.Facts) {
	w := min(76, r.W-6)
	h := min(24, r.H-4)
	if a.ui.overlay == overlayInput {
		h = 8
	}
	box := render.Rect{
		X: r.X + (r.W-w)/2,
		Y: r.Y + (r.H-h)/2,
		W: w,
		H: h,
	}
	a.screen.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1

	switch a.ui.overlay {
	case overlayInput:
		if a.ui.dialog == nil {
			return
		}
		a.screen.DrawTruncated(x, y, iw, a.ui.dialog.title, pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, iw, a.ui.dialog.hint, pal.Muted, pal.Surface, vt.AttrItalic)
		y += 2
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
		modeTag := "NORMAL"
		tagBG, tagFG := pal.SurfaceHi, pal.Cyan
		if a.ui.overlayInsert {
			modeTag = "INSERT"
			tagBG, tagFG = pal.Emerald, pal.Bg
		}
		tx := a.screen.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1
		a.screen.DrawTruncated(tx, y, iw-(tx-x)-1, a.ui.dialog.buf.String(), pal.Text, pal.Bg, 0)
		if a.ui.overlayInsert {
			a.screen.SetCursor(tx+min(a.ui.dialog.buf.Cursor(), max(iw-(tx-x)-2, 0)), y, true)
			a.screen.DrawText(x, box.Y+box.H-2, iw, "enter confirm · esc normal · Readline (ctrl+a/e/w/u/k/y)", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawText(x, box.Y+box.H-2, iw, "h/l/w/b/0/$/x/C Vim motions · i/a insert · enter confirm · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayPalette, overlayActions:
		title := "Command Palette — 100% Catalog Parity (:)"
		if a.ui.overlay == overlayActions {
			title = "Contextual Minor-Mode Actions (;)"
		}
		a.screen.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
		modeTag := "NORMAL"
		tagBG, tagFG := pal.SurfaceHi, pal.Cyan
		if a.ui.overlayInsert {
			modeTag = "INSERT"
			tagBG, tagFG = pal.Emerald, pal.Bg
		}
		tx := a.screen.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1
		a.screen.DrawTruncated(tx, y, iw-(tx-x)-1, "> "+a.ui.overlayBuf.String(), pal.Amber, pal.Bg, vt.AttrBold)
		if a.ui.overlayInsert {
			a.screen.SetCursor(tx+2+min(a.ui.overlayBuf.Cursor(), max(iw-(tx-x)-4, 0)), y, true)
		}
		y += 2

		items := a.overlayActionsList(facts)
		cur := clampIdx(a.ui.overlayIdx, len(items))
		maxRows := box.H - 6
		start := 0
		if cur >= maxRows {
			start = cur - maxRows + 1
		}
		for i := start; i < len(items) && i < start+maxRows; i++ {
			sp := items[i]
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			a.screen.DrawTruncated(x+1, y, 22, sp.ID, pal.Cyan, bg, vt.AttrBold)
			a.screen.DrawTruncated(x+24, y, iw-36, sp.Title, pal.Text, bg, 0)
			a.screen.DrawTruncated(x+iw-11, y, 10, sp.DefaultKey, pal.Amber, bg, 0)
			y++
		}
		if a.ui.overlayInsert {
			a.screen.DrawText(x, box.Y+box.H-2, iw, "↑↓ or ctrl+n/p move · enter run · esc normal (for j/k)", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawText(x, box.Y+box.H-2, iw, "j/k/g/G/ctrl+d/u move · i or / filter · enter run · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayPicker:
		if a.ui.picker == nil {
			return
		}
		filtered := a.filteredPickerItems()
		title := fmt.Sprintf("%s  (%d / %d)", a.ui.picker.title, len(filtered), len(a.ui.picker.items))
		a.screen.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
		modeTag := "NORMAL"
		tagBG, tagFG := pal.SurfaceHi, pal.Cyan
		if a.ui.overlayInsert {
			modeTag = "INSERT"
			tagBG, tagFG = pal.Emerald, pal.Bg
		}
		tx := a.screen.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1
		a.screen.DrawTruncated(tx, y, iw-(tx-x)-1, "> "+a.ui.overlayBuf.String(), pal.Amber, pal.Bg, vt.AttrBold)
		if a.ui.overlayInsert {
			a.screen.SetCursor(tx+2+min(a.ui.overlayBuf.Cursor(), max(iw-(tx-x)-4, 0)), y, true)
		}
		y += 2

		cur := clampIdx(a.ui.overlayIdx, len(filtered))
		maxRows := box.H - 6
		start := 0
		if cur >= maxRows {
			start = cur - maxRows + 1
		}
		if len(filtered) == 0 {
			a.screen.DrawText(x+1, y, iw-2, "No matching items.", pal.Muted, pal.Surface, vt.AttrItalic)
		}
		for i := start; i < len(filtered) && i < start+maxRows; i++ {
			it := filtered[i]
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, bg, 0)
				a.screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			col := pal.SemanticColor(it.color)
			lx := x + 2
			if it.badge != "" {
				lx = a.screen.DrawText(lx, y, 12, it.badge+" ", col, bg, vt.AttrBold)
			}
			a.screen.DrawTruncated(lx, y, iw-(lx-x)-20, it.label, pal.Text, bg, vt.AttrBold)
			if it.detail != "" {
				a.screen.DrawTruncated(x+iw-19, y, 18, it.detail, pal.Muted, bg, 0)
			}
			y++
		}
		if a.ui.overlayInsert {
			a.screen.DrawText(x, box.Y+box.H-2, iw, "type to autocomplete · ↑↓ or ctrl+n/p · enter select · esc normal", pal.Muted, pal.Surface, 0)
		} else {
			a.screen.DrawText(x, box.Y+box.H-2, iw, "j/k/g/G/ctrl+d/u move · i or / filter · enter select · esc close", pal.Muted, pal.Surface, 0)
		}

	case overlayHelp:
		a.screen.DrawText(x, y, iw, "Contextual Help — Active Major & Emacs Minor Modes (?)", pal.Accent, pal.Surface, vt.AttrBold)
		y++
		a.screen.DrawTruncated(x, y, iw, fmt.Sprintf("Page: %s · Major: %s · Minor: %s", facts.Page, facts.MajorMode, strings.Join(facts.MinorModes, ", ")), pal.Emerald, pal.Surface, 0)
		y += 2
		bindings := a.keymap.ActiveBindings(facts)
		for i, b := range bindings {
			if y >= box.Y+box.H-2 {
				break
			}
			if i < a.ui.overlayIdx {
				continue
			}
			a.screen.DrawText(x+1, y, 10, b.Key, pal.Amber, pal.Surface, vt.AttrBold)
			a.screen.DrawTruncated(x+12, y, 24, b.Action, pal.Cyan, pal.Surface, 0)
			a.screen.DrawTruncated(x+37, y, iw-38, fmt.Sprintf("[%s] %s", b.Mode, b.Label), pal.TextDim, pal.Surface, 0)
			y++
		}
		a.screen.DrawText(x, box.Y+box.H-2, iw, "j/k scroll · esc close", pal.Muted, pal.Surface, 0)
	}
}

func (a *App) overlayActionsList(facts domain.Facts) []catalog.ActionSpec {
	all := a.catalog.Search(a.ui.overlayBuf.String())
	if a.ui.overlay != overlayActions {
		return all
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

func (a *App) filteredPickerItems() []pickerItem {
	if a.ui.picker == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(a.ui.overlayBuf.String()))
	if q == "" {
		return a.ui.picker.items
	}
	var prefixHits, subHits, fuzzyHits []pickerItem
	for _, it := range a.ui.picker.items {
		hay := strings.ToLower(it.label + " " + it.id + " " + it.detail + " " + it.badge)
		lbl := strings.ToLower(it.label)
		if strings.HasPrefix(lbl, q) || strings.HasPrefix(strings.ToLower(it.id), q) {
			prefixHits = append(prefixHits, it)
		} else if strings.Contains(hay, q) {
			subHits = append(subHits, it)
		} else if fuzzySubseq(hay, q) {
			fuzzyHits = append(fuzzyHits, it)
		}
	}
	out := make([]pickerItem, 0, len(prefixHits)+len(subHits)+len(fuzzyHits))
	out = append(out, prefixHits...)
	out = append(out, subHits...)
	out = append(out, fuzzyHits...)
	return out
}

func fuzzySubseq(hay, needle string) bool {
	hi := 0
	for _, nr := range needle {
		found := false
		for hi < len(hay) {
			if rune(hay[hi]) == nr {
				hi++
				found = true
				break
			}
			hi++
		}
		if !found {
			return false
		}
	}
	return true
}

func (a *App) openInputDialog(title, hint, initial string, onSubmit func(string)) {
	if initial == "" && a.ui.overlayDrafts != nil {
		if saved := a.ui.overlayDrafts[title]; saved != "" {
			initial = saved
		}
	}
	a.ui.overlay = overlayInput
	a.ui.overlayInsert = true
	a.ui.dialog = &inputDialog{
		title:    title,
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
			a.ui.overlay = overlayNone
			a.ui.dialog = nil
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
			a.ui.dialog.buf.HandleReadline(k)
			return
		}
		if k.Name == "q" {
			a.saveOverlayInputDraft()
			a.ui.overlay = overlayNone
			a.ui.dialog = nil
			return
		}
		if _, enterIns := a.ui.dialog.buf.HandleVimMotion(k.Name, 1); enterIns {
			a.ui.overlayInsert = true
		}

	case overlayHelp:
		if k.Name == "esc" || k.Name == "q" || k.Name == "?" {
			a.ui.overlay = overlayNone
			return
		}
		total := len(a.keymap.ActiveBindings(a.currentFacts()))
		switch k.Name {
		case "j", "down":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+1, total)
		case "k", "up":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-1, total)
		case "ctrl+d":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+8, total)
		case "ctrl+u":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-8, total)
		case "g":
			a.ui.overlayIdx = 0
		case "G":
			a.ui.overlayIdx = clampIdx(total-1, total)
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
				a.ui.overlay = overlayNone
				a.executeBoundAction(chosen.ID, nil)
			}
			return
		}
		if a.ui.overlayInsert {
			switch k.Name {
			case "down", "ctrl+n":
				a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+1, len(items))
			case "up", "ctrl+p":
				a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-1, len(items))
			default:
				if a.ui.overlayBuf.HandleReadline(k) {
					a.ui.overlayIdx = 0
				}
			}
			return
		}
		// NORMAL mode inside Palette / Actions modal: full Vim navigation!
		switch k.Name {
		case "j", "down":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+1, len(items))
		case "k", "up":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-1, len(items))
		case "ctrl+d":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+8, len(items))
		case "ctrl+u":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-8, len(items))
		case "g", "H":
			a.ui.overlayIdx = 0
		case "M":
			a.ui.overlayIdx = clampIdx(len(items)/2, len(items))
		case "G", "L":
			a.ui.overlayIdx = clampIdx(len(items)-1, len(items))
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
			a.ui.overlay = overlayNone
			a.ui.picker = nil
			return
		}
		if k.Name == "enter" {
			if len(items) > 0 {
				chosen := items[clampIdx(a.ui.overlayIdx, len(items))]
				fn := a.ui.picker.onSelect
				a.ui.overlay = overlayNone
				a.ui.picker = nil
				if fn != nil {
					fn(chosen)
				}
			}
			return
		}
		if a.ui.overlayInsert {
			switch k.Name {
			case "down", "ctrl+n":
				a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+1, len(items))
			case "up", "ctrl+p":
				a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-1, len(items))
			default:
				if a.ui.overlayBuf.HandleReadline(k) {
					a.ui.overlayIdx = 0
				}
			}
			return
		}
		switch k.Name {
		case "j", "down":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+1, len(items))
		case "k", "up":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-1, len(items))
		case "ctrl+d":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx+8, len(items))
		case "ctrl+u":
			a.ui.overlayIdx = clampIdx(a.ui.overlayIdx-8, len(items))
		case "g", "H":
			a.ui.overlayIdx = 0
		case "M":
			a.ui.overlayIdx = clampIdx(len(items)/2, len(items))
		case "G", "L":
			a.ui.overlayIdx = clampIdx(len(items)-1, len(items))
		case "i", "a", "A", "/":
			a.ui.overlayInsert = true
		case "q":
			a.ui.overlay = overlayNone
			a.ui.picker = nil
		}
	}
}
