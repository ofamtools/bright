package form

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/composer"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

func compactFieldsEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.multiline_compact_fields", true)
}

func visualLinesEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_visual_lines", true)
}

func isTextField(fld Field) bool {
	if fld.IsAddRow || Structured(fld) {
		return false
	}
	switch fld.Type {
	case domain.PropBool, domain.PropInt, domain.PropRef, domain.PropEnum, domain.PropMultiEnum, domain.PropTags, domain.PropColor, domain.PropJSON:
		return false
	default:
		return true
	}
}

func (p *Page) fieldExpanded(idx int, s page.Snapshot) bool {
	if idx < 0 || idx >= len(p.fields) {
		return false
	}
	fld := p.displayField(p.fields[idx], s)
	if !isTextField(fld) {
		return false
	}
	focused := idx == clamp(p.fieldIdx, len(p.fields))
	if !compactFieldsEnabled(s) {
		return true
	}
	switch p.fieldExpandMode(p.fields[idx]) {
	case ExpandAlways:
		return true
	case ExpandFocus:
		return focused
	default:
		return focused && p.editingText
	}
}

// valueRows is how many rows the value of a field takes in a column of valW, most at the most.
func (p *Page) valueRows(idx, valW, most int, s page.Snapshot) int {
	if idx < 0 || idx >= len(p.fields) || !p.fieldExpanded(idx, s) {
		return 1
	}
	text, cur := domain.FormatValue(p.displayField(p.fields[idx], s).Value), 0
	if p.editingAt(idx) {
		text, cur = p.editBuf.String(), p.editBuf.Cursor()
	}
	if text == "" {
		return 1
	}
	wrapped, _, _ := composer.WrapRichInput(text, cur, max(valW-2, 4), composer.PillsFor(s))
	return max(1, min(most, len(wrapped)))
}

// wrapEditor makes the keys for lines go by the lines on the screen.
func (p *Page) wrapEditor(w int, s page.Snapshot) {
	p.editBuf.SetWrapWidth(w)
	p.editBuf.SetWrapMode(textedit.WrapInput)
	p.editBuf.SetVisualLines(visualLinesEnabled(s))
}

func compactPreview(text string) (first string, extra int) {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) <= 1 {
		return norm, 0
	}
	return lines[0], len(lines) - 1
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if p.flip {
		p.drawFlip(c, s)
		return
	}
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, box.W-4, box.Y+1

	hIcon, hColName := styleFor(s, p.rec.Kind)
	hCol := pal.SemanticColor(hColName)
	heading := p.rec.Title()
	if !p.draft {
		heading = "Edit " + heading
	}
	hx := sc.DrawTruncated(x, y, iw-20, heading, pal.Accent, pal.Surface, vt.AttrBold) + 1
	sc.DrawBadge(hx, y, x+iw, hIcon+" "+p.rec.Kind, pal.Bg, hCol, true)
	y++

	modeLabel, modeBG := "FORM NAV", pal.Cyan
	subHint := "alt+v layout: " + Layout(s) + " · e edit · j/k/tab field · space/h/l adjust · esc close"
	if p.editingText {
		modeLabel, modeBG = "INSERT", pal.Emerald
		subHint = "enter save field · shift+enter newline · esc done editing · Readline (ctrl+a/e/w/u/k/y, ctrl+_ undo)"
	}
	mx := sc.DrawBadge(x, y, x+iw, modeLabel, pal.Bg, modeBG, true) + 1
	sc.DrawTruncated(mx, y, x+iw-mx, subHint, pal.Muted, pal.Surface, 0)
	y++
	sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)

	footerY := box.Y + box.H - 2
	pl := p.plan(box, s)
	top := p.firstField(pl, s)
	rendered := 0
	y = pl.y
	for i, end := top, pl.y+pl.rows; i < len(p.fields) && y < end; i++ {
		h := p.fieldHeight(i, pl, s)
		rows := h - p.spaceBelow(i, pl, s)
		if y+rows > end && i > top && i != clamp(p.fieldIdx, len(p.fields)) {
			break
		}
		p.drawField(sc, s, pl, i, y, min(rows, end-y), pal)
		y += h
		rendered++
	}
	sc.DrawScrollBadge(x+iw, box.Y+1, top, rendered, len(p.fields), pal, pal.Surface)
	if pl.bar > 0 {
		p.drawBar(sc, s, pl, footerY-pl.bar, pal)
	}

	if p.draft {
		msg, fg := p.placeHint(s)+"ctrl+s submit · enter edit/pick · esc back", pal.Muted
		if p.errMsg != "" {
			msg, fg = p.errMsg, pal.Rose
		}
		sc.FillRect(render.Rect{X: x, Y: footerY, W: iw, H: 1}, ' ', fg, pal.Surface, 0)
		sc.DrawTruncated(x, footerY, iw, msg, fg, pal.Surface, 0)
		return
	}
	foot := p.placeHint(s) + "j/k or tab move · space/h/l toggle/cycle/step · enter pick/edit · esc close"
	if p.editingText {
		foot = "INSERT · enter save · shift+enter newline · esc back to fields · ctrl+_ undo"
	}
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}

func drawExpandedTextField(sc *render.Screen, x, y, w, h int, valStr string, rowBG vt.Color, pal render.Palette, pills composer.Pills) {
	edW := max(w-2, 4)
	wrapped, _, _ := composer.WrapRichInput(valStr, 0, edW, pills)
	for row := 0; row < h && row < len(wrapped); row++ {
		if row == h-1 && len(wrapped) > h {
			composer.DrawCompactRichOverflow(sc, x, y+row, w, wrapped[row], len(wrapped)-h, pal.Text, pal.Muted, rowBG, 0, pal)
			continue
		}
		composer.DrawRichLine(sc, x, y+row, w, wrapped[row], pal.Text, rowBG, 0, pal)
	}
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

func drawFieldWidget(sc *render.Screen, s page.Snapshot, x, y, w int, fld Field, enumStyle string, focused bool, rowBG vt.Color, pal render.Palette, pills composer.Pills) {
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
			composer.DrawCompactRichLine(sc, x, y, w, valStr, pal.Text, pal.Muted, rowBG, 0, pal, pills)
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
