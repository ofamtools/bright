package form

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-edit/textedit"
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
	actionH    int // action buttons row below the bar, or 0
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
	if p.hasActions() {
		pl.actionH = 1
	}
	pl.rows = max(1, box.H-6-pl.bar-pl.actionH-notice.Height(p.notice))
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
	if p.shown.Out(idx) {
		return 0
	}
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
	case p.fields[idx].IsAddRow, p.shown.Out(idx):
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
		if p.shown.Out(i) {
			continue
		}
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
	p.fieldIdx = p.shown.Index(p.shown.At(clamp(p.fieldIdx, len(p.fields))))
	if p.lastH > 0 {
		p.scroll = p.firstField(p.plan(render.Rect{W: p.lastW, H: p.lastH}, s), s)
	}
}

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
	case domain.PropBool, domain.PropInt, domain.PropRef, domain.PropEnum, domain.PropMultiEnum, domain.PropTags, domain.PropColor, domain.PropIcon, domain.PropJSON:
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

// Flipped reports whether the form is one property of a page that turned into its input.
func (p *Page) Flipped() bool { return p.flip }

// FlipHeight is the height that a flipped form needs at width w.
func (p *Page) FlipHeight(w int, s page.Snapshot) int {
	return 1 + p.valueRows(0, max(4, w-1), maxFlipRows, s)
}
