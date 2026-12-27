package custom

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/navstage"
	"bright/internal/render"
	"bright/internal/vt"
)

// headingLines lays out a heading, which is also a part in the list of the template nav.
func headingLines(text string, level, width int, pal render.Palette) []line {
	fg := pal.Accent
	if level <= 1 {
		fg = pal.Amber
	} else if level >= 3 {
		fg = pal.Cyan
	}
	var out []line
	for i, wl := range render.Wrap(text, width) {
		l := line{text: wl, fg: fg, bg: pal.Bg, attrs: vt.AttrBold}
		if i == 0 {
			l.nav, l.depth = strings.TrimSpace(text), level-1
		}
		out = append(out, l)
	}
	return out
}

// navLines are the lines that begin a part of the page.
func navLines(lines []line) []int {
	var out []int
	for i, l := range lines {
		if l.nav != "" {
			out = append(out, i)
		}
	}
	return out
}

func navItems(lines []line) []navstage.Item {
	var out []navstage.Item
	least := -1
	for _, i := range navLines(lines) {
		l := lines[i]
		depth := l.depth
		if l.act.kind != actSection {
			depth += len(l.inside)
		}
		if least < 0 || depth < least {
			least = depth
		}
		out = append(out, navstage.Item{Title: l.nav, Depth: depth, Color: l.fg})
	}
	for i := range out {
		out[i].Depth -= least
	}
	return out
}

// partAt is the part that line at is in.
func partAt(starts []int, at int) int {
	in := 0
	for i, start := range starts {
		if start <= at {
			in = i
		}
	}
	return in
}

// fit works out for a size whether the list of parts is there, and how wide the text is.
func (p *Page) fit(area render.Rect, rec domain.Record, s page.Snapshot) {
	wanted := takesKeys(s) && rec.Template() == domain.TemplateNav
	parts := 0
	if wanted {
		parts = len(navLines(p.lines(rec, textWidth(area.W), render.Palette{}, s)))
	}
	p.rail.Fit(area.W, wanted, parts)
	_, stage := p.rail.Split(area)
	p.width, p.height = textWidth(stage.W), textHeight(area.H)
}

func (p *Page) toPart(i int, s page.Snapshot) {
	rec, ok := p.open(s)
	if !ok {
		return
	}
	lines := p.lines(rec, p.width, render.Palette{}, s)
	if starts := navLines(lines); len(starts) > 0 {
		at := starts[max(0, min(i, len(starts)-1))]
		p.moveTo(at, lines)
		p.scroll.SelectTop(at, len(lines))
	}
}

// navFacts are what the keys and the motions need to know while the page has a list of parts.
func (p *Page) navFacts(f *page.Facts, lines []line) {
	switch starts := navLines(lines); {
	case !p.rail.Shown():
	case p.rail.Focused() && len(starts) > 0:
		f.Extra["inNav"] = "true"
		f.Cursor = page.Cursor{At: partAt(starts, f.Cursor.At), Size: len(starts), Chrome: 4, RowHeight: 1}
	default:
		f.Extra["hubFocus"] = "true" // esc comes to the page, and goes back to the list
	}
}
