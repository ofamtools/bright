package form

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/composer"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

// LayoutSetting is how forms look. One renderer draws all of them.
const LayoutSetting = "ui.form_layout"

// The values of LayoutSetting.
const (
	LayoutScaffold  = "scaffold"  // the label, and below it the input, which grows while it is written in
	LayoutBottom    = "bottom"    // one line for each field, and the text is written in a bar at the bottom
	LayoutEditorial = "editorial" // like a page to read; a field turns into its input where it stands
)

var layouts = []string{LayoutScaffold, LayoutBottom, LayoutEditorial}

const (
	maxInlineRows = 12 // of an input inside the form
	maxFlipRows   = 24 // of an input that stands on a page by itself
	maxProseRows  = 8  // of a long text in the editorial layout
	roomyHeight   = 30 // from here on the scaffold has an empty line between two fields
	barHeight     = 15 // a form needs this height for a bar at the bottom
)

// Layout is the chosen layout of forms.
func Layout(s page.Snapshot) string {
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: LayoutSetting}); ok {
			if name := strings.ToLower(strings.TrimSpace(rec.StringProp("value"))); slices.Contains(layouts, name) {
				return name
			}
		}
	}
	return LayoutScaffold
}

// RowsFor is how many rows some short fields need in the chosen layout.
func RowsFor(fields int, s page.Snapshot) int {
	if Layout(s) == LayoutScaffold {
		return 2 * fields
	}
	return fields
}

func nextLayout(s page.Snapshot) []page.Effect {
	next := layouts[(slices.Index(layouts, Layout(s))+1)%len(layouts)]
	return []page.Effect{
		page.Patch{Ref: domain.Ref{Kind: "setting", ID: LayoutSetting}, Props: map[string]any{"value": next}, Status: true},
		page.Status{Text: "Form layout: " + next},
	}
}

// plan is where the parts of a form go in a box.
type plan struct {
	layout     string
	x, y, w    int // the fields
	rows       int // for the fields
	bar        int // below the fields, or 0
	labelW     int
	typeW      int
	valX, valW int
	gap        int
}

func (p *Page) plan(box render.Rect, s page.Snapshot) plan {
	pl := plan{layout: Layout(s), x: box.X + 2, y: box.Y + 4, w: max(8, box.W-4)}
	switch pl.layout {
	case LayoutBottom:
		pl.labelW, pl.typeW = min(22, pl.w/3), 9
		pl.valX = pl.x + pl.labelW + pl.typeW
	case LayoutEditorial:
		pl.labelW = min(24, pl.w/3)
		pl.valX = pl.x + pl.labelW
	default:
		pl.labelW, pl.typeW, pl.valX = min(32, pl.w/2), 9, pl.x
		if box.H >= roomyHeight {
			pl.gap = 1
		}
	}
	pl.valW = max(10, pl.x+pl.w-pl.valX)
	if pl.layout == LayoutBottom && box.H >= barHeight && len(p.fields) > 0 {
		pl.bar = 5
		if p.editingText {
			lines, _, _ := composer.WrapRichInput(p.editBuf.String(), p.editBuf.Cursor(), max(pl.w-2, 4), composer.PillsFor(s))
			pl.bar = 1 + max(4, min(len(lines), (box.H-6)/2))
		}
	}
	pl.rows = max(1, box.H-6-pl.bar)
	return pl
}

func (p *Page) editingAt(idx int) bool {
	return p.editingText && idx == clamp(p.fieldIdx, len(p.fields))
}

// inputRows is the height of the value of a field.
func (p *Page) inputRows(idx int, pl plan, s page.Snapshot) int {
	if pl.bar > 0 && p.editingAt(idx) {
		return 1 // it is written in the bar
	}
	return p.valueRows(idx, pl.valW, min(maxInlineRows, max(1, pl.rows-1)), s)
}

// prose is a long text of the editorial layout, or nil when the value fits next to its label.
func (p *Page) prose(idx int, pl plan, s page.Snapshot) []view.RichLine {
	if s == nil || pl.layout != LayoutEditorial || p.editingAt(idx) {
		return nil
	}
	fld := p.displayField(p.fields[idx], s)
	text := strings.TrimSpace(domain.FormatValue(fld.Value))
	if !isTextField(fld) || !strings.Contains(text, "\n") && render.StringWidth(composer.PillsFor(s).Plain(text)) <= pl.valW {
		return nil
	}
	return view.Rich(s, refpill.For(s).Names(), text, max(8, pl.w-3))
}

// fieldHeight is the height of a field with the empty line below it, if it has one (see spaceBelow).
func (p *Page) fieldHeight(idx int, pl plan, s page.Snapshot) int {
	if p.fields[idx].IsAddRow {
		return 1
	}
	switch pl.layout {
	case LayoutBottom:
		return p.inputRows(idx, pl, s)
	case LayoutEditorial:
		if p.editingAt(idx) {
			pl.valW = pl.w
			return 2 + p.inputRows(idx, pl, s)
		}
		if prose := p.prose(idx, pl, s); len(prose) > 0 {
			return 2 + min(len(prose), maxProseRows)
		}
		return 1
	}
	return 1 + p.inputRows(idx, pl, s) + pl.gap
}

// spaceBelow is how many empty lines fieldHeight has at the end of a field.
func (p *Page) spaceBelow(idx int, pl plan, s page.Snapshot) int {
	switch {
	case p.fields[idx].IsAddRow:
		return 0
	case pl.layout == LayoutEditorial && (p.editingAt(idx) || len(p.prose(idx, pl, s)) > 0):
		return 1
	}
	return pl.gap
}

// firstField is the field at the top: the focused one is always in view, and no room stays
// empty at the end.
func (p *Page) firstField(pl plan, s page.Snapshot) int {
	n := len(p.fields)
	if n == 0 {
		return 0
	}
	cur := clamp(p.fieldIdx, n)
	top := max(0, min(p.scroll, cur))
	used := 0
	for i := cur; i >= top; i-- {
		used += p.fieldHeight(i, pl, s)
		if used > pl.rows && i < cur {
			top = i + 1
			break
		}
	}
	used = 0
	for i := n - 1; i >= 0; i-- {
		if used += p.fieldHeight(i, pl, s); used > pl.rows {
			return min(top, i+1)
		}
	}
	return 0
}

// lastField is the last field that is wholly in view.
func (p *Page) lastField(top int, pl plan, s page.Snapshot) int {
	last, used := top, 0
	for i := top; i < len(p.fields); i++ {
		space := p.spaceBelow(i, pl, s)
		if used += p.fieldHeight(i, pl, s) - space; used > pl.rows {
			break
		}
		used += space
		last = i
	}
	return last
}

// settle keeps the focused field in view.
func (p *Page) settle(s page.Snapshot) {
	p.fieldIdx = clamp(p.fieldIdx, len(p.fields))
	if p.lastH > 0 {
		p.scroll = p.firstField(p.plan(render.Rect{W: p.lastW, H: p.lastH}, s), s)
	}
}

// drawField draws one field into rows lines, without the empty line below it.
func (p *Page) drawField(sc *render.Screen, s page.Snapshot, pl plan, i, y, rows int, pal render.Palette) {
	fld, focused := p.displayField(p.fields[i], s), i == clamp(p.fieldIdx, len(p.fields))
	prose := p.prose(i, pl, s)
	area := render.Rect{X: pl.x - 1, Y: y, W: pl.w + 2, H: rows}
	sc.AddHit(render.HitZone{Rect: area, Scope: "modal", Kind: "field", ID: fld.Name, Index: i})

	bg, labelFG := pal.Surface, pal.TextDim
	if focused {
		bg, labelFG = pal.FocusBg, pal.Text
		sc.FillRect(area, ' ', pal.Text, bg, 0)
		for row := range rows {
			sc.SetCell(area.X, y+row, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}
	if fld.IsAddRow {
		fg := pal.Emerald
		if focused {
			fg = pal.Focus
		}
		sc.DrawTruncated(pl.x+1, y, pl.w-2, fld.Label+"  (press Enter)", fg, bg, vt.AttrBold)
		return
	}
	sc.DrawTruncated(pl.x+1, y, pl.labelW-2, fld.Label, labelFG, bg, vt.AttrBold)
	if pl.typeW > 0 {
		sc.DrawTruncated(pl.x+pl.labelW, y, pl.typeW-1, string(fld.Type), pal.Muted, bg, 0)
	}

	valX, valY, valW, valBG := pl.valX, y, pl.valW, bg
	editing := p.editingAt(i) && pl.bar == 0
	switch {
	case pl.layout == LayoutScaffold:
		valY++
		if !focused {
			valBG = pal.Bg
			sc.FillRect(render.Rect{X: valX, Y: valY, W: valW, H: rows - 1}, ' ', pal.Text, valBG, 0)
		}
	case pl.layout == LayoutEditorial && editing:
		valX, valY, valW = pl.x, y+1, pl.w
	case len(prose) > 0:
		p.drawProse(sc, s, pl.x+2, y+1, max(8, pl.w-3), rows-1, prose, bg, pal)
		return
	}
	valH := rows - (valY - y)
	if valH <= 0 {
		return
	}
	pills := composer.PillsFor(s)
	if editing {
		if at, of := p.drawEditor(sc, s, render.Rect{X: valX, Y: valY, W: valW, H: valH}, pal); of > valH && valY > y {
			drawLineCount(sc, pl.x+pl.w, y, at, of, bg, pal)
		}
		return
	}
	if p.editingAt(i) {
		fld.Value = p.editBuf.String()
	}
	if pl.layout == LayoutScaffold {
		valX, valW = valX+1, valW-2
	}
	if valH > 1 && isTextField(fld) {
		drawExpandedTextField(sc, valX, valY, valW, valH, domain.FormatValue(fld.Value), valBG, pal, pills)
		return
	}
	style := enumWidgetMode(s)
	if pl.layout == LayoutEditorial && !focused {
		fld = chosenOnly(fld)
	}
	drawFieldWidget(sc, s, valX, valY, valW, fld, style, focused, valBG, pal, pills)
}

// chosenOnly is a field for reading: of its options, it has only the chosen ones.
func chosenOnly(fld Field) Field {
	switch fld.Type {
	case domain.PropEnum:
		fld.Options = slices.DeleteFunc(slices.Clone(fld.Options), func(opt string) bool {
			return !slices.Contains(domain.Strings(fld.Value), opt) && opt != domain.FormatValue(fld.Value)
		})
	case domain.PropMultiEnum, domain.PropTags:
		fld.Options = domain.Strings(fld.Value)
	}
	return fld
}

func (p *Page) drawProse(sc *render.Screen, s page.Snapshot, x, y, w, h int, prose []view.RichLine, bg vt.Color, pal render.Palette) {
	pills := refpill.For(s).Names()
	for row := 0; row < h && row < len(prose); row++ {
		if row == h-1 && len(prose) > h {
			sc.DrawTruncated(x, y+row, w, fmt.Sprintf("… %d more lines", len(prose)-row), pal.Muted, bg, vt.AttrItalic)
			return
		}
		prose[row].Draw(sc, x, y+row, w, pills, refpill.Look{FG: pal.Text, BG: bg}, pal)
	}
}

// drawEditor draws the text that is being written. It returns the line of the caret, from 1,
// and how many lines there are.
func (p *Page) drawEditor(sc *render.Screen, s page.Snapshot, r render.Rect, pal render.Palette) (at, of int) {
	w := max(r.W-2, 4)
	p.wrapEditor(w, s)
	sc.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	lines, row, col := composer.WrapRichInput(p.editBuf.String(), p.editBuf.Cursor(), w, composer.PillsFor(s))
	top := max(0, min(row-r.H/2, len(lines)-r.H))
	for i := 0; i < r.H && top+i < len(lines); i++ {
		composer.DrawRichLine(sc, r.X+1, r.Y+i, w, lines[top+i], pal.Amber, pal.Bg, vt.AttrBold, pal)
	}
	sc.SetCursor(r.X+1+min(col, w-1), r.Y+row-top, true)
	return row + 1, len(lines)
}

func drawLineCount(sc *render.Screen, right, y, at, of int, bg vt.Color, pal render.Palette) {
	text := fmt.Sprintf("line %d of %d", at, of)
	w := render.StringWidth(text)
	sc.DrawText(right-w, y, w, text, pal.Muted, bg, 0)
}

// drawBar draws the bar at the bottom: the input, or the whole value of the focused field.
func (p *Page) drawBar(sc *render.Screen, s page.Snapshot, pl plan, y int, pal render.Palette) {
	cur := clamp(p.fieldIdx, len(p.fields))
	fld := p.displayField(p.fields[cur], s)
	if fld.IsAddRow {
		return
	}
	if p.editingText {
		sc.DrawHLine(pl.x, y, pl.w, pal.Focus, pal.Surface)
		sc.DrawTruncated(pl.x+1, y, max(pl.w-2, 8), fmt.Sprintf(" EDIT %s (%s) · shift+enter newline ", fld.Label, fld.Type), pal.Emerald, pal.Surface, vt.AttrBold)
		if at, of := p.drawEditor(sc, s, render.Rect{X: pl.x, Y: y + 1, W: pl.w, H: pl.bar - 1}, pal); of > pl.bar-1 {
			drawLineCount(sc, pl.x+pl.w-1, y, at, of, pal.Surface, pal)
		}
		return
	}
	text := domain.FormatValue(fld.Value)
	if fld.Type == domain.PropRef && fld.TargetKind != "" {
		text = refLabel(s, fld.TargetKind, text)
	} else if isTextField(fld) {
		text = composer.PillsFor(s).Plain(text)
	}
	lines := render.Wrap(text, pl.w)
	if text == "" {
		lines = render.Wrap("(empty — press enter/i to edit)", pl.w)
	} else if compactFieldsEnabled(s) && isTextField(fld) && !p.fieldExpanded(cur, s) {
		if first, extra := compactPreview(text); extra > 0 {
			lines = []string{fmt.Sprintf("%s… (+%dL)", first, extra), "(press i or enter to expand & edit multi-line)"}
		}
	}
	sc.DrawModalPreview(pl.x, y, pl.w, pl.bar, fmt.Sprintf("%s (%s)", fld.Label, fld.Type), lines, pal)
}

// Flipped reports whether the form is one property of a page that turned into its input.
func (p *Page) Flipped() bool { return p.flip }

// FlipHeight is the height that a flipped form needs at width w.
func (p *Page) FlipHeight(w int, s page.Snapshot) int {
	return 1 + p.valueRows(0, max(4, w-1), maxFlipRows, s)
}

// drawFlip draws the one property where it stood on the page.
func (p *Page) drawFlip(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	if len(p.fields) == 0 || box.H < 1 {
		return
	}
	fld := p.displayField(p.fields[0], s)
	sc.FillRect(box, ' ', pal.Text, pal.FocusBg, 0)
	for row := range box.H {
		sc.SetCell(box.X, box.Y+row, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
	}
	sc.AddHit(render.HitZone{Rect: box, Scope: "modal", Kind: "field", ID: fld.Name})
	right := box.X + box.W
	hint, fg := p.placeHint(s)+"enter edit · esc back", pal.Muted
	if p.editingText {
		hint = "enter save · shift+enter newline · esc back"
	}
	if p.errMsg != "" {
		hint, fg = p.errMsg, pal.Rose
	}
	x := sc.DrawTruncated(box.X+2, box.Y, box.W/3, fld.Label, pal.Text, pal.FocusBg, vt.AttrBold) + 2
	sc.DrawTruncated(x, box.Y, right-x-1, hint, fg, pal.FocusBg, 0)
	in := render.Rect{X: box.X + 1, Y: box.Y + 1, W: box.W - 1, H: box.H - 1}
	if in.H < 1 {
		return
	}
	if p.editingText {
		if at, of := p.drawEditor(sc, s, in, pal); of > in.H {
			drawLineCount(sc, right-1, box.Y, at, of, pal.FocusBg, pal)
		}
		return
	}
	drawFieldWidget(sc, s, in.X+1, in.Y, in.W-2, fld, enumWidgetMode(s), true, pal.FocusBg, pal, composer.PillsFor(s))
}
