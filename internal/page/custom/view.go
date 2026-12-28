package custom

import (
	"cmp"
	_ "embed"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/tui/value"
)

//go:embed view.json
var viewRecord []byte

var text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag

// sight is what the picture that is drawn now shows of a page.
type sight struct {
	ruler   *render.Screen // it only tells how wide something gets
	rec     domain.Record
	lines   []line
	at, top int // of the lines: the one with the cursor, and the first one in sight
	rows    int // so many are in sight
	area    render.Rect
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.sight.area = c.Area
	p.host.Draw(c, s)
}

// read gives the host the lines in sight. The page scrolls by itself, since its cursor follows what it is on.
func (p *Page) read(s page.Snapshot) declarative.Reading {
	rec, ok := p.open(s)
	if !ok {
		return declarative.Reading{Values: func() []value.Field { return []value.Field{flag("missing", true)} }}
	}
	see, keys, area := p.sight, takesKeys(s), p.sight.area
	_, stage := p.rail.Split(area)
	lines, viewH := p.lines(rec, textWidth(stage.W), s), textHeight(area.H)
	see.rec, see.lines, see.at = rec, lines, p.scroll.At(len(lines))
	see.top = p.scroll.At(scrollStops(len(lines), viewH))
	if keys {
		see.top = min(p.scroll.Top(), scrollStops(len(lines), viewH)-1)
	}
	inSight := lines[see.top:min(len(lines), see.top+viewH)]
	see.rows = len(inSight)
	out := declarative.Reading{Values: func() []value.Field { return p.values(rec, textWidth(area.W), s) }}
	for i, l := range inSight {
		cursor := keys && see.top+i == see.at && !p.rail.Focused()
		out.Lines = append(out.Lines, declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field { return l.values(cursor) }})
	}
	return out
}

func (p *Page) values(rec domain.Record, width int, s page.Snapshot) []value.Field {
	var meta []string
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
		text("ticks", ticks.String()), text("ticksTone", ticks.tone()), text("title", rec.Title()), text("meta", strings.Join(meta, " · ")),
		{Name: "dotsW", Value: value.IntOf(width - page.DrawRightDots(p.sight.ruler, 12, width, -1, rec, 0, render.Palette{}, s))},
		flag("rail", p.rail.Shown()), text("keys", p.footer(s)),
	}
}

// footer names the keys that work now.
func (p *Page) footer(s page.Snapshot) string {
	foot := "j/k/ctrl+u/d scroll · gg/G top/bottom · e edit · g r relate · g v pages · ctrl+o back"
	if see := p.sight; takesKeys(s) && len(see.lines) > 0 {
		foot = hint(see.lines[see.at]) + " · J/K next place · e edit · g v pages · ctrl+o back"
	}
	switch {
	case p.rail.Focused():
		return "j/k section · enter or l goes in · e edit · g v pages · ctrl+o back"
	case p.rail.Shown():
		return "esc sections · " + foot
	}
	return foot
}

func (l line) values(cursor bool) []value.Field {
	return []value.Field{
		flag("cursor", cursor), flag("lit", cursor && l.act.kind != actNone), flag("raised", l.raised), flag("rule", l.rule),
		flag("rich", l.rich != nil), text("lead", l.lead), flag("tabs", len(l.tabs) > 0),
		toned("text", l.text, l.tone), flag("bold", l.weight == "bold"), flag("italic", l.weight == "italic"),
		text("count", l.count.String()), text("countTone", l.count.tone()), text("after", l.after),
	}
}

// painters draw what a view has no words for: texts with pills in them, any number of tabs, and what the
// pages share.
func (p *Page) painters() map[string]declarative.Painter {
	see := p.sight
	return map[string]declarative.Painter{
		"rich": func(at declarative.Place) {
			look := refpill.Look{FG: at.Fore, BG: at.Back, Attrs: at.Attrs}
			see.lines[see.top+at.Line].rich.Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, refpill.Set{}, look, at.Canvas.Palette)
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
