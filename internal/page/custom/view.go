package custom

import (
	"cmp"
	_ "embed"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRecord []byte

var text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag

// sight is what one picture shows of a page.
type sight struct {
	rec     domain.Record
	lines   []line
	at, top int // of the lines: the one with the cursor, and the first one in sight
	rows    int // so many are in sight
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
	*p.area = c.Area
	p.host.Draw(c, s)
}

// read gives the host the lines in sight. The page scrolls by itself, since its cursor follows what it is on.
func (p *Page) read(see *sight, s page.Snapshot) declarative.Reading {
	rec, ok := p.open(s)
	if !ok {
		return declarative.Reading{Values: func() []value.Field { return []value.Field{flag("missing", true)} }}
	}
	keys, area := takesKeys(s), *p.area
	_, stage := p.rail.Split(area)
	lines, viewH := p.lines(rec, textWidth(stage.W), s), textHeight(area.H)
	see.rec, see.lines, see.at = rec, lines, p.scroll.At(len(lines))
	see.top = p.scroll.At(scrollStops(len(lines), viewH))
	if keys {
		see.top = min(p.scroll.Top(), max(0, len(lines)-1))
		if !p.scroll.ScrollPastEnd() {
			see.top = min(see.top, scrollStops(len(lines), viewH)-1)
		}
	}
	inSight := lines[see.top:min(len(lines), see.top+viewH)]
	see.rows = len(inSight)
	out := declarative.Reading{Values: func() []value.Field { return p.values(see, textWidth(area.W), s) }}
	for i, l := range inSight {
		absIdx := see.top + i
		cursor := keys && absIdx == see.at && !p.rail.Focused()
		out.Lines = append(out.Lines, declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field { return lineValues(l, absIdx, cursor) }})
	}
	return out
}

func (p *Page) values(see *sight, width int, s page.Snapshot) []value.Field {
	var meta []string
	rec := see.rec
	if slug := rec.StringProp("slug"); slug != "" {
		meta = append(meta, slug)
	}
	if tid := rec.StringProp("taskId"); tid != "" {
		meta = append(meta, "◆ "+s.TaskTitle(tid))
	}
	if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" {
		meta = append(meta, sum)
	}
	var ticks progress
	if takesKeys(s) {
		ticks = progressOf(checksOf(rec))
	}
	return []value.Field{
		text("kind", cmp.Or(rec.StringProp("pageKind"), "markdown")), flag("pinned", rec.BoolProp("pinned")),
		text("ticks", countText(ticks)), text("ticksTone", countTone(ticks)), text("title", rec.Title()), text("meta", strings.Join(meta, " · ")),
		{Name: "dotsW", Value: value.IntOf(width - page.DrawRightDots(p.ruler, 12, width, -1, rec, 0, render.Palette{}, s))},
		flag("rail", p.rail.Shown()), text("keys", p.footer(see, s)),
	}
}

const (
	defaultHalfUpKey   = "ctrl+u"
	defaultNavBackKey  = "ctrl+o"
	defaultRelateKey   = "g r"
	defaultPagesKey    = "g v"
	defaultSectionEdit = "e"
)

// footer names the keys that work now.
func (p *Page) footer(see *sight, s page.Snapshot) string {
	editKey := page.ActionKey(s, "record.set", defaultSectionEdit)
	pagesKey := page.ActionKey(s, "page.open", defaultPagesKey)
	backKey := page.ActionKey(s, "ui.nav.back", defaultNavBackKey)
	relateKey := page.ActionKey(s, "relation.add", defaultRelateKey)
	jKey, kKey := page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")
	topKey, botKey := page.MotionKey(s, "first", 1, "gg"), page.MotionKey(s, "last", 1, "G")
	tail := []string{
		page.Hint("edit", editKey),
		page.Hint("pages", pagesKey),
		page.Hint("back", backKey),
	}
	foot := page.JoinHints(
		page.Hint("scroll", jKey, kKey, defaultHalfUpKey, "d"),
		page.Hint("top/bottom", topKey, botKey),
		page.Hint("edit", editKey),
		page.Hint("relate", relateKey),
		page.Hint("pages", pagesKey),
		page.Hint("back", backKey),
	)
	if takesKeys(s) && len(see.lines) > 0 {
		nextK := page.CommandKey(s, "custom_page", "next_place", 0, "J")
		prevK := page.CommandKey(s, "custom_page", "previous_place", 0, "K")
		parts := append([]string{hint(see.lines[see.at], p.itemIdx), page.Hint("next place", nextK, prevK)}, tail...)
		foot = page.JoinHints(parts...)
	}
	switch {
	case p.rail.Focused():
		parts := append([]string{page.Hint("section", jKey, kKey), page.HintWith(" or ", "goes in", "enter", "l")}, tail...)
		return page.JoinHints(parts...)
	case p.rail.Shown():
		return page.JoinHints(page.Hint("sections", "esc"), foot)
	}
	return foot
}

func lineValues(l line, absIdx int, cursor bool) []value.Field {
	return []value.Field{
		text("rowIdx", strconv.Itoa(absIdx)),
		flag("cursor", cursor), flag("lit", cursor && len(lineInteractiveItems(l)) > 0), flag("raised", l.raised), flag("rule", l.rule),
		flag("rich", l.rich != nil), text("lead", l.lead), flag("tabs", len(l.tabs) > 0),
		toned("text", l.text, l.tone), flag("bold", l.weight == "bold"), flag("italic", l.weight == "italic"),
		text("count", countText(l.count)), text("countTone", countTone(l.count)), text("after", l.after),
	}
}

// painters draw what a view has no words for: texts with pills in them, any number of tabs, and what the
// pages share.
func (p *Page) painters(see *sight) map[string]declarative.Painter {
	return map[string]declarative.Painter{
		"rich": func(at declarative.Place) {
			idx := see.top + at.Line
			l := see.lines[idx]
			look := refpill.Look{FG: at.Fore, BG: at.Back, Attrs: at.Attrs}
			l.rich.Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, refpill.Set{}, look, at.Canvas.Palette)
			if takesKeys(at.Snapshot) && idx == see.at && !p.rail.Focused() {
				highlightFocusedItem(at.Canvas.Screen, at.Rect, lineActiveAction(l, p.itemIdx), at.Canvas.Palette)
			}
		},
		"tabs": func(at declarative.Place) {
			x, pal := at.Rect.X, at.Canvas.Palette
			for _, t := range see.lines[see.top+at.Line].tabs {
				fg, bg := pal.TextDim, pal.SurfaceHi
				if t.open {
					fg, bg = pal.Bg, pal.Accent
				} else if t.hidden {
					fg, bg = pal.Muted, pal.Bg
				}
				x = at.Canvas.Screen.DrawBadge(x+1, at.Rect.Y, at.Rect.X+at.Rect.W, t.text, fg, bg, t.open)
			}
		},
		"dots": func(at declarative.Place) {
			page.DrawRightDots(at.Canvas.Screen, at.Rect.X+12, at.Rect.X+at.Rect.W, at.Rect.Y, see.rec, at.Back, at.Canvas.Palette, at.Snapshot)
		},
		"rail": func(at declarative.Place) {
			pal := at.Canvas.Palette
			p.rail.Draw(at.Canvas.Screen, at.Rect, navItems(see.lines, pal), partAt(navLines(see.lines), see.at), at.Canvas.Live, pal)
		},
		"position": func(at declarative.Place) {
			at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, see.top, see.rows, len(see.lines), at.Canvas.Palette, at.Canvas.Palette.Surface)
		},
	}
}

// highlightFocusedItem applies theme focus styling to the active link or checkbox span
// on the focused line without mutating page state or calling DrawText.
func highlightFocusedItem(scr *render.Screen, rect render.Rect, act action, pal render.Palette) {
	if act.span.end <= act.span.start {
		return
	}
	x0 := rect.X + act.span.start
	x1 := min(rect.X+rect.W, rect.X+act.span.end)
	if x0 >= x1 {
		return
	}
	switch act.kind {
	case actLink:
		for x := x0; x < x1; x++ {
			c := scr.CellAt(x, rect.Y)
			c.FG, c.BG = pal.Bg, pal.Focus
			c.Attrs |= vt.AttrBold | vt.AttrUnderline
			scr.SetCell(x, rect.Y, c)
		}
	case actTick:
		for x := x0; x < x1; x++ {
			c := scr.CellAt(x, rect.Y)
			c.FG, c.BG = pal.Focus, pal.FocusBg
			c.Attrs |= vt.AttrBold
			scr.SetCell(x, rect.Y, c)
		}
	}
}
