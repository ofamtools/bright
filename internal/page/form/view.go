package form

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRecord []byte

var text, flag = declarative.Text, declarative.Flag

func number(name string, n int) value.Field { return value.Field{Name: name, Value: value.IntOf(n)} }

// fit shortens a text the way the screen does, for a column that is as wide as the form says.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return runewidth.Truncate(s, w, "…")
}

// sight is what one picture shows of a form.
type sight struct {
	pl   plan
	top  int
	rows []seen // one for each line of the host
}

// seen is a field in sight, or the empty line below one.
type seen struct {
	idx     int
	fld     Field
	focused bool
	blank   bool
	h       int
	prose   []view.RichLine
}

func (p *Page) withHost() *Page {
	see := &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Painters: p.painters(see),
		Read: func(s page.Snapshot) declarative.Reading { return p.read(see, s) },
		Do:   func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.readRules(s)
	p.area = c.Area
	if p.flip && (len(p.fields) == 0 || c.Area.H < 1) {
		return
	}
	p.host.Draw(c, s)
}

// read gives the host the fields in sight. The form scrolls by itself, since the focused field stays in view.
func (p *Page) read(see *sight, s page.Snapshot) declarative.Reading {
	see.rows = nil
	if p.flip {
		see.rows = []seen{{fld: p.displayField(p.fields[0], s), focused: true}}
		return declarative.Reading{Values: func() []value.Field { return p.flipValues(see, s) }}
	}
	see.pl = p.plan(p.area, s)
	see.top = p.firstField(see.pl, s)
	out := declarative.Reading{Values: func() []value.Field { return p.frameValues(see, s) }}
	add := func(row seen) {
		see.rows = append(see.rows, row)
		out.Lines = append(out.Lines, declarative.Line{
			Key: strconv.Itoa(len(see.rows)), Height: row.h, Values: func() []value.Field { return p.rowValues(see.pl, row, s) },
		})
	}
	cur := clamp(p.fieldIdx, len(p.fields))
	_, onAction := p.FocusedAction()
	for i, left := see.top, see.pl.rows; i < len(p.fields) && left > 0; i++ {
		if p.shown.Out(i) {
			continue
		}
		space := p.spaceBelow(i, see.pl, s)
		rows := p.fieldHeight(i, see.pl, s) - space
		if rows > left && len(see.rows) > 0 && i != cur {
			break
		}
		add(seen{idx: i, fld: p.displayField(p.fields[i], s), focused: i == cur && !onAction, h: min(rows, left), prose: p.prose(i, see.pl, s)})
		if left -= rows; space > 0 && left > 0 {
			add(seen{blank: true, h: min(space, left)})
			left -= space
		}
	}
	return out
}

func (p *Page) flipValues(see *sight, s page.Snapshot) []value.Field {
	hint, area := p.placeHint(s)+page.JoinHints(page.Hint("edit", "enter"), page.Hint("back", "esc")), p.area
	if p.editingText {
		hint = page.JoinHints(page.Hint("save", "enter"), page.Hint("newline", "shift+enter"), page.Hint("back", "esc"))
	}
	if p.errMsg != "" {
		hint = p.errMsg
	}
	return []value.Field{
		flag("flip", true), flag("editing", p.editingText), flag("failed", p.errMsg != ""), text("hint", hint),
		text("label", fit(see.rows[0].fld.Label, area.W/3)), text("count", p.caretLine(area.W-1, area.H-1, s)),
	}
}

// frameValues are what stands around the fields.
func (p *Page) frameValues(see *sight, s page.Snapshot) []value.Field {
	heading, mode := p.rec.Title(), " FORM NAV "
	hint := page.JoinHints(
		page.Hint("layout: "+see.pl.layout, defaultLayoutKey),
		page.Hint("edit", "e"),
		page.Hint("field", "j", "k", "tab"),
		page.Hint("adjust", "space", "h", "l"),
		page.Hint("close", "esc"),
	)
	foot := p.placeHint(s) + page.JoinHints(
		page.HintWith(" or ", "move", "j/k", "tab"),
		page.Hint("toggle/cycle/step", "space", "h", "l"),
		page.Hint("pick/edit", "enter"),
		page.Hint("close", "esc"),
	)
	if !p.draft {
		heading = "Edit " + heading
	}
	if p.exMode {
		mode = " COMMAND "
		foot = ":" + p.exBuf.String() + "▌"
	} else if p.editingText {
		mode = " INSERT "
		hint = page.JoinHints(
			page.Hint("save field", "enter"),
			page.Hint("newline", "shift+enter"),
			page.Hint("done editing", "esc"),
			"Readline ("+defaultReadlineHome+"/e/w/u/k/y, ctrl+_ undo)",
		)
		foot = page.JoinHints(
			"INSERT",
			page.Hint("save", "enter"),
			page.Hint("newline", "shift+enter"),
			page.Hint("back to fields", "esc"),
			page.Hint("undo", "ctrl+_"),
		)
	}
	failed := !p.exMode && p.errMsg != ""
	if failed {
		foot = p.errMsg
	} else if !p.exMode && p.draft {
		foot = p.placeHint(s) + page.JoinHints(
			page.Hint("submit", defaultSubmitKey),
			page.Hint("edit/pick", "enter"),
			page.Hint("back", "esc"),
		)
	}
	out := []value.Field{
		text("heading", fit(heading, p.area.W-24)), text("mode", mode), text("hint", hint), text("foot", foot),
		flag("editing", p.editingText || p.exMode), flag("failed", failed), number("barH", see.pl.bar), number("barInputH", see.pl.bar-1),
		number("actionH", see.pl.actionH), flag("hasActions", see.pl.actionH > 0),
		text("notice", notice.Text(p.notice, p.noticeTone)), number("noticeH", notice.Height(p.notice)), flag("hasNotice", notice.Height(p.notice) > 0), flag("noticeRose", p.noticeTone == notice.ToneRose), flag("noticeCyan", p.noticeTone == notice.ToneCyan),
		text("contextual", p.contextLine()), flag("hasContextual", !p.editingText && !p.exMode && p.contextLine() != ""),
	}
	if see.pl.bar > 0 {
		if fld := p.displayField(p.fields[clamp(p.fieldIdx, len(p.fields))], s); !fld.IsAddRow {
			out = append(out, flag("bar", true), text("count", p.caretLine(see.pl.w, see.pl.bar-1, s)),
				text("barTitle", fmt.Sprintf(" EDIT %s (%s) · shift+enter newline ", fld.Label, fld.Type)))
		}
	}
	return out
}

func (p *Page) rowValues(pl plan, row seen, s page.Snapshot) []value.Field {
	if row.blank {
		return []value.Field{number("h", row.h)}
	}
	editor := p.editingAt(row.idx) && pl.bar == 0
	stacked := pl.layout == LayoutScaffold
	below := pl.layout == LayoutEditorial && (editor || len(row.prose) > 0)
	out := []value.Field{
		number("h", row.h), number("inputH", row.h-1), flag("field", !row.fld.IsAddRow), flag("add", row.fld.IsAddRow), flag("here", row.focused),
		text("rail", strings.Repeat("▌\n", row.h-1)+"▌"), text("label", p.labelText(row, pl.labelW-2)), number("labelW", pl.labelW),
		text("type", fit(string(row.fld.Type), pl.typeW-1)), number("typeW", pl.typeW),
		flag("twoPart", stacked || below), flag("clicks", true), flag("well", editor || stacked && !row.focused), flag("editor", editor), flag("prose", len(row.prose) > 0), flag("preset", row.fld.Preset),
	}
	if row.fld.IsAddRow {
		out = append(out, text("addLabel", row.fld.Label+"  (press Enter)"))
	}
	if editor && (stacked || below) {
		w := pl.valW
		if below {
			w = pl.w
		}
		out = append(out, text("count", p.caretLine(w, row.h-1, s)))
	}
	return out
}

// caretLine says where the caret is in a text that is higher than its editor, or "".
func (p *Page) caretLine(w, h int, s page.Snapshot) string {
	if !p.editingText || h < 1 {
		return ""
	}
	lines, at, _ := composer.WrapRichInput(p.editBuf.String(), p.editBuf.Cursor(), max(w-2, 4), composer.PillsFor(s))
	if len(lines) <= h {
		return ""
	}
	return fmt.Sprintf("line %d of %d", at+1, len(lines))
}

// painters draw what a view has no words for: the widget of a value, texts with pills in them, the caret, and
// colors that a noun has by itself.
func (p *Page) painters(see *sight) map[string]declarative.Painter {
	row := func(at declarative.Place) seen { return see.rows[max(0, at.Line)] }
	return map[string]declarative.Painter{
		"field":      func(at declarative.Place) { clickable(at, "field", row(at).fld.Name, row(at).idx) },
		"all_fields": func(at declarative.Place) { clickable(at, "all_fields", "all_fields", 0) },
		"value":      func(at declarative.Place) { p.drawValue(at, row(at), see.pl.layout) },
		"prose":      func(at declarative.Place) { drawProse(at, row(at).prose) },
		"editor": func(at declarative.Place) {
			if at.Rect.H > 0 {
				p.drawEditor(at)
			}
		},
		"kind": func(at declarative.Place) {
			icon, color := styleFor(at.Snapshot, p.rec.Kind)
			pal := at.Canvas.Palette
			at.Canvas.Screen.DrawBadge(at.Rect.X, at.Rect.Y, at.Rect.X+at.Rect.W, icon+" "+p.rec.Kind, pal.Bg, pal.SemanticColor(color), true)
		},
		"position": func(at declarative.Place) {
			shown := 0
			for _, r := range see.rows {
				if !r.blank {
					shown++
				}
			}
			pal := at.Canvas.Palette
			at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, p.shown.At(see.top), shown, p.shown.Count(), pal, pal.Surface)
		},
		"preview": p.drawPreview,
		"actions": p.drawActions,
	}
}

func (p *Page) drawValue(at declarative.Place, row seen, layout string) {
	r, fld := at.Rect, row.fld
	if r.H < 1 {
		return
	}
	pills, pal := composer.PillsFor(at.Snapshot), at.Canvas.Palette
	if !p.flip {
		if p.editingAt(row.idx) {
			fld.Value = p.editBuf.String()
		}
		if r.H > 1 && isTextField(fld) {
			drawExpandedTextField(at.Canvas.Screen, r.X, r.Y, r.W, r.H, domain.FormatValue(fld.Value), at.Back, pal, pills)
			return
		}
		if layout == LayoutEditorial && !row.focused {
			fld = chosenOnly(fld)
		}
	}
	drawFieldWidget(at.Canvas.Screen, at.Snapshot, r.X, r.Y, r.W, fld, enumWidgetMode(at.Snapshot), row.focused, at.Back, pal, pills)
}

func drawProse(at declarative.Place, prose []view.RichLine) {
	r, pal, pills := at.Rect, at.Canvas.Palette, refpill.For(at.Snapshot).Names()
	for i := 0; i < r.H && i < len(prose); i++ {
		if i == r.H-1 && len(prose) > r.H {
			at.Canvas.Screen.DrawTruncated(r.X, r.Y+i, r.W, fmt.Sprintf("… %d more lines", len(prose)-i), pal.Muted, at.Back, vt.AttrItalic)
			return
		}
		prose[i].Draw(at.Canvas.Screen, r.X, r.Y+i, r.W, pills, refpill.Look{FG: pal.Text, BG: at.Back}, pal)
	}
}

// drawEditor draws the text that is being written, with its caret in sight.
func (p *Page) drawEditor(at declarative.Place) {
	sc, r, pal, w := at.Canvas.Screen, at.Rect, at.Canvas.Palette, max(at.Rect.W-2, 4)
	p.wrapEditor(w, at.Snapshot)
	lines, row, col := composer.WrapRichInput(p.editBuf.String(), p.editBuf.Cursor(), w, composer.PillsFor(at.Snapshot))
	top := max(0, min(row-r.H/2, len(lines)-r.H))
	for i := 0; i < r.H && top+i < len(lines); i++ {
		composer.DrawRichLine(sc, r.X+1, r.Y+i, w, lines[top+i], pal.Amber, pal.Bg, vt.AttrBold, pal)
	}
	sc.SetCursor(r.X+1+min(col, w-1), r.Y+row-top, true)
}

// drawPreview shows the whole value of the focused field at the bottom.
func (p *Page) drawPreview(at declarative.Place) {
	r, s, cur := at.Rect, at.Snapshot, clamp(p.fieldIdx, len(p.fields))
	fld := p.displayField(p.fields[cur], s)
	text := domain.FormatValue(fld.Value)
	if fld.Type == domain.PropRef && fld.TargetKind != "" {
		text = refLabel(s, fld.TargetKind, text)
	} else if isTextField(fld) {
		text = composer.PillsFor(s).Plain(text)
	}
	lines := render.Wrap(text, r.W)
	if text == "" {
		lines = render.Wrap("(empty — press enter/i to edit)", r.W)
	} else if compactFieldsEnabled(s) && isTextField(fld) && !p.fieldExpanded(cur, s) {
		if first, extra := compactPreview(text); extra > 0 {
			lines = []string{fmt.Sprintf("%s… (+%dL)", first, extra), "(press i or enter to expand & edit multi-line)"}
		}
	}
	at.Canvas.Screen.DrawModalPreview(r.X, r.Y, r.W, r.H, fmt.Sprintf("%s (%s)", fld.Label, fld.Type), lines, at.Canvas.Palette)
}
