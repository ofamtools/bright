package form

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, box.W-4, box.Y+1

	hIcon, hColName := styleFor(s, p.rec.Kind)
	hCol := pal.SemanticColor(hColName)
	hx := sc.DrawTruncated(x, y, iw-20, "Edit "+p.rec.Title(), pal.Accent, pal.Surface, vt.AttrBold) + 1
	sc.DrawBadge(hx, y, x+iw, hIcon+" "+p.rec.Kind, pal.Bg, hCol, true)
	y++

	enumStyle := enumWidgetMode(s)
	modeLabel, modeBG := "FORM NAV", pal.Cyan
	if p.editingText {
		modeLabel, modeBG = "INSERT", pal.Emerald
	}
	mx := sc.DrawBadge(x, y, x+iw, modeLabel, pal.Bg, modeBG, true) + 1
	subHint := fmt.Sprintf("enum:%s · j/k/tab field · space/h/l adjust · enter edit/pick · esc close", enumStyle)
	if p.editingText {
		subHint = "enter save field · esc done editing · Readline (ctrl+a/e/w/u/k/y, ctrl+_ undo)"
	}
	sc.DrawTruncated(mx, y, x+iw-mx, subHint, pal.Muted, pal.Surface, 0)
	y++
	sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	footerY := box.Y + box.H - 2
	previewH := 0
	if box.H >= 15 && len(p.fields) > 0 {
		previewH = 5
	}
	avail := max(1, footerY-y-previewH)
	cur := clamp(p.fieldIdx, len(p.fields))
	scroll := p.scroll
	if cur < scroll {
		scroll = cur
	}
	if cur >= scroll+avail {
		scroll = cur - avail + 1
	}

	labelW := min(22, iw/3)
	typeW := 8
	valX := x + labelW + typeW + 1
	valW := max(10, x+iw-valX)

	rendered := 0
	for i := scroll; i < len(p.fields) && rendered < avail; i++ {
		fld := p.displayField(p.fields[i], s)
		rendered++
		focused := i == cur
		rowBG := pal.Surface
		if focused {
			rowBG = pal.FocusBg
		}
		sc.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1}, ' ', pal.Text, rowBG, 0)
		if focused {
			sc.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}
		if fld.IsAddRow {
			col := pal.Emerald
			if focused {
				col = pal.Focus
			}
			sc.DrawTruncated(x+1, y, iw-2, fld.Label+"  (press Enter)", col, rowBG, vt.AttrBold)
			y++
			continue
		}

		lblFG := pal.TextDim
		if focused {
			lblFG = pal.Text
		}
		sc.DrawTruncated(x+1, y, labelW-1, fld.Label, lblFG, rowBG, vt.AttrBold)
		sc.DrawTruncated(x+labelW, y, typeW, string(fld.Type), pal.Muted, rowBG, 0)

		if focused && p.editingText {
			sc.FillRect(render.Rect{X: valX, Y: y, W: valW, H: 1}, ' ', pal.Text, pal.Bg, 0)
			visTxt, visCur := render.WindowLine(p.editBuf.String(), p.editBuf.Cursor(), max(valW-2, 4))
			sc.DrawText(valX+1, y, max(valW-2, 4), visTxt, pal.Amber, pal.Bg, vt.AttrBold)
			if previewH == 0 {
				sc.SetCursor(valX+1+min(visCur, max(valW-3, 0)), y, true)
			}
			y++
			continue
		}

		drawFieldWidget(sc, s, valX, y, valW, fld, enumStyle, focused, rowBG, pal)
		y++
	}
	sc.DrawScrollBadge(x+iw, box.Y+1, scroll, rendered, len(p.fields), pal, pal.Surface)

	if previewH > 0 {
		fld := p.displayField(p.fields[cur], s)
		py := footerY - previewH
		if p.editingText && !fld.IsAddRow {
			sc.DrawHLine(x, py, iw, pal.Focus, pal.Surface)
			head := fmt.Sprintf(" EDIT %s (%s) · alt+enter newline ", fld.Label, fld.Type)
			sc.DrawTruncated(x+1, py, max(iw-2, 8), head, pal.Emerald, pal.Surface, vt.AttrBold)
			edH := previewH - 1
			edW := max(iw-2, 10)
			sc.FillRect(render.Rect{X: x, Y: py + 1, W: iw, H: edH}, ' ', pal.Text, pal.Bg, 0)
			wrapped, curRow, curCol := render.WrapInput(p.editBuf.String(), p.editBuf.Cursor(), edW)
			scrollRow := 0
			if curRow >= edH {
				scrollRow = curRow - edH + 1
			}
			for row := 0; row < edH; row++ {
				idx := scrollRow + row
				if idx >= len(wrapped) {
					break
				}
				sc.DrawText(x+1, py+1+row, edW, wrapped[idx], pal.Amber, pal.Bg, vt.AttrBold)
			}
			sc.SetCursor(x+1+min(curCol, edW-1), py+1+(curRow-scrollRow), true)
		} else if !fld.IsAddRow {
			valText := domain.FormatValue(fld.Value)
			if fld.Type == domain.PropRef && fld.TargetKind != "" {
				valText = refLabel(s, fld.TargetKind, valText)
			}
			if valText == "" {
				valText = "(empty — press enter/i to edit)"
			}
			head := fmt.Sprintf("%s (%s)", fld.Label, fld.Type)
			sc.DrawModalPreview(x, py, iw, previewH, head, render.Wrap(valText, iw), pal)
		}
	}

	if p.draft {
		msg, fg := "ctrl+s submit · enter edit/pick · esc back", pal.Muted
		if p.errMsg != "" {
			msg, fg = p.errMsg, pal.Rose
		}
		sc.FillRect(render.Rect{X: x, Y: footerY, W: iw, H: 1}, ' ', fg, pal.Surface, 0)
		sc.DrawTruncated(x, footerY, iw, msg, fg, pal.Surface, 0)
		return
	}
	foot := "j/k or tab move · space/h/l toggle/cycle/step · enter pick/edit · esc close"
	if p.editingText {
		foot = "INSERT · enter save · alt+enter newline · esc back to fields · ctrl+_ undo"
	}
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}

func (p *Page) displayField(field Field, s page.Snapshot) Field {
	if p.draft && p.required[field.Name] {
		field.Label += " *"
	}
	if field.Type == domain.PropRef && field.TargetKind != "" && effectiveLabelProp(s, field.TargetKind) != "title" {
		field.Type = domain.PropString
		field.Value = "◆ " + referenceLabel(s, field.TargetKind, domain.FormatValue(field.Value)) + " ▾"
	}
	if Structured(field) {
		field.Type = domain.PropJSON
		field.Value = Summary(field.Value)
	}
	return field
}

func drawFieldWidget(sc *render.Screen, s page.Snapshot, x, y, w int, fld Field, enumStyle string, focused bool, rowBG vt.Color, pal render.Palette) {
	switch fld.Type {
	case domain.PropBool:
		if domain.Truthy(fld.Value) {
			sc.DrawBadge(x, y, x+w, "● ON ", pal.Bg, pal.Emerald, true)
		} else {
			sc.DrawBadge(x, y, x+w, "○ OFF", pal.Muted, pal.SurfaceHi, false)
		}

	case domain.PropInt:
		pill := fmt.Sprintf("◀  %d  ▶", IntValue(fld.Value))
		fg := pal.Cyan
		if focused {
			fg = pal.Amber
		}
		sc.DrawTruncated(x, y, w, pill, fg, rowBG, vt.AttrBold)

	case domain.PropColor:
		hexStr := strings.TrimSpace(domain.FormatValue(fld.Value))
		swCol := render.Hex(hexStr)
		cx := x
		if !swCol.IsDefault() {
			cx = sc.DrawText(cx, y, 3, "██ ", swCol, rowBG, 0)
		}
		sc.DrawTruncated(cx, y, x+w-cx, hexStr, pal.Text, rowBG, vt.AttrBold)

	case domain.PropRef:
		lbl := refLabel(s, fld.TargetKind, domain.FormatValue(fld.Value))
		rIcon, rColName := styleFor(s, fld.TargetKind)
		rCol := pal.SemanticColor(rColName)
		bg, fg := pal.SurfaceHi, rCol
		if focused {
			bg, fg = rCol, pal.Bg
		}
		sc.DrawBadge(x, y, x+w, rIcon+" "+lbl+" ▾", fg, bg, true)

	case domain.PropMultiEnum, domain.PropTags:
		selected := map[string]bool{}
		vals := domain.Strings(fld.Value)
		for _, v := range vals {
			selected[v] = true
		}
		opts := fld.Options
		if len(opts) == 0 {
			opts = vals
		}
		if len(opts) == 0 {
			sc.DrawTruncated(x, y, w, "[ none selected ▾ ]", pal.Muted, rowBG, vt.AttrItalic)
			return
		}
		cx := x
		for _, opt := range opts {
			if cx >= x+w-4 {
				break
			}
			if selected[opt] {
				cx = sc.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
			} else {
				cx = sc.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	case domain.PropEnum:
		cur := strings.TrimSpace(domain.FormatValue(fld.Value))
		if enumStyle == "multiselect" {
			sel := map[string]bool{}
			for _, v := range domain.Strings(fld.Value) {
				sel[v] = true
			}
			cx := x
			for _, opt := range fld.Options {
				if cx >= x+w-4 {
					break
				}
				if sel[opt] {
					cx = sc.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
				} else {
					cx = sc.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
				}
			}
			return
		}
		if enumStyle == "dropdown" || len(fld.Options) > 6 || len(fld.Options) == 0 {
			lbl := cur
			if lbl == "" {
				lbl = "(choose)"
			}
			bg, fg := pal.SurfaceHi, pal.Amber
			if focused {
				bg, fg = pal.Amber, pal.Bg
			}
			sc.DrawBadge(x, y, x+w, lbl+" ▾", fg, bg, true)
			return
		}
		cx := x
		for _, opt := range fld.Options {
			if cx >= x+w-4 {
				break
			}
			if opt == cur {
				cx = sc.DrawBadge(cx, y, x+w, "● "+opt, pal.Bg, pal.Accent, true) + 1
			} else {
				cx = sc.DrawBadge(cx, y, x+w, "○ "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	default:
		valStr := domain.FormatValue(fld.Value)
		if valStr == "" {
			sc.DrawTruncated(x, y, w, "— (enter to edit)", pal.Muted, rowBG, vt.AttrItalic)
		} else {
			sc.DrawTruncated(x, y, w, valStr, pal.Text, rowBG, 0)
		}
	}
}

func styleFor(s page.Snapshot, kind string) (icon, color string) {
	if s == nil {
		return "◆", "cyan"
	}
	return s.Style(kind)
}

func enumWidgetMode(s page.Snapshot) string {
	if s == nil {
		return "radio"
	}
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: "ui.enum_widget"}); ok {
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("value"))) {
		case "dropdown":
			return "dropdown"
		case "multiselect":
			return "multiselect"
		case "radio":
			return "radio"
		}
	}
	return "radio"
}

func refLabel(s page.Snapshot, targetKind, id string) string {
	if strings.TrimSpace(id) == "" {
		return "(none)"
	}
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: targetKind, ID: id}); ok {
			return rec.Title()
		}
	}
	return id
}

func effectiveLabelProp(s page.Snapshot, kind string) string {
	if s != nil {
		for _, sc := range s.Schemas() {
			if sc.Kind == kind {
				return sc.EffectiveLabelProp()
			}
		}
	}
	return domain.NounSchema{Kind: kind}.EffectiveLabelProp()
}

func referenceLabel(s page.Snapshot, kind, id string) string {
	if id == "" {
		return ""
	}
	if s != nil {
		if target, ok := s.Record(domain.Ref{Kind: kind, ID: id}); ok {
			label, _, _ := strings.Cut(strings.TrimSpace(target.Label(effectiveLabelProp(s, kind))), "\n")
			return render.Truncate(strings.TrimSpace(label), 96)
		}
	}
	return id
}
