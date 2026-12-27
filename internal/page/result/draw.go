package result

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	margin    = 2
	columnGap = 2
	columnMax = 24
	titleMin  = 24
	markWidth = 2
	resultMax = 28
	sampled   = 200 // rows that decide how wide a column is
	ageColumn = "\x00age"
	partCol   = "\x00part"
	nounCol   = "\x00noun"
)

// column is one property or field beside the title.
type column struct {
	name, label string
	w           int
}

type layout struct {
	ok           bool
	x, w         int
	head         []string // the lines under the title
	top          int      // the first row or line of text
	rows, footer int
	formY, formH int
}

func (p *Page) layout() layout {
	w, h := p.lastW, p.lastH
	if w < 30 || h < 10 {
		return layout{}
	}
	lay := layout{ok: true, x: margin, w: w - 2*margin, footer: h - 1}
	lay.head = p.header(lay.w)
	lay.top = 2 + len(lay.head) + 1
	if p.ask.alone() {
		lay.formY, lay.formH = lay.top, p.ask.height(lay.footer-lay.top)
		return lay
	}
	if !p.reading() {
		lay.top++ // the names of the columns
	}
	lay.rows = lay.footer - 1 - lay.top
	switch {
	case p.ask.isOpen():
		lay.formH = min(p.ask.height(lay.footer*2/3), lay.footer-2)
		lay.formY = lay.footer - lay.formH
		lay.rows = lay.formY - lay.top
	case p.stripShown():
		lay.rows -= stripLines
	}
	lay.rows = max(1, lay.rows)
	return lay
}

// header explains the answer: what the action does, what was filled in, and short values
// that came with it.
func (p *Page) header(w int) []string {
	about := p.answer
	if p.ask.alone() {
		about = p.ask.about()
	}
	out := render.Wrap(view.Unmarked(about.About), w)
	if len(out) > 2 {
		out = []string{out[0], runewidth.Truncate(out[1], w-1, "") + "…"}
	}
	if p.ask.alone() {
		return out
	}
	line := func(values []page.Value) string {
		var parts []string
		for _, v := range values {
			parts = append(parts, v.Label+": "+v.Text)
		}
		return strings.Join(parts, " · ")
	}
	if len(p.answer.Values) > 0 {
		out = append(out, "With "+line(p.answer.Values))
	}
	if p.body.size() > 0 && len(p.body.beside()) > 0 {
		out = append(out, line(p.body.beside()))
	}
	return out
}

// textLines lays out the text that is shown.
func (p *Page) textLines(w int, pal render.Palette) []view.MarkdownLine {
	if p.view == viewText && p.body.isPlain() {
		var out []view.MarkdownLine
		for _, line := range strings.Split(strings.TrimRight(p.body.words(), "\n"), "\n") {
			line = strings.ReplaceAll(line, "\t", "    ")
			for _, part := range strings.Split(runewidth.Wrap(line, max(1, w)), "\n") {
				out = append(out, view.MarkdownLine{Text: part, FG: pal.Text})
			}
		}
		return out
	}
	text := p.words()
	if p.view == viewText {
		for _, more := range append([]string{p.answer.Message}, p.answer.Warnings...) {
			if more != "" {
				text = more + "\n\n" + text
			}
		}
	}
	return view.Markdown(text, max(1, w), pal, pal.Text)
}

// rank puts the status first and an id last.
func rank(c column) int {
	switch {
	case strings.HasSuffix(strings.ToLower(c.name), "status"):
		return 0
	case c.name == "id":
		return 2
	}
	return 1
}

// fitColumns gives each column the width of what is in it. Those that are empty or do not
// fit are left out.
func (p *Page) fitColumns(s page.Snapshot) []column {
	room := p.lastW - 2*margin - titleMin - 6 - markWidth
	if p.lastW == 0 {
		room = 100
	}
	if p.choice.ran() {
		room -= p.resultWidth() + columnGap
	}
	var out []column
	for _, c := range p.body.columns(s) {
		for _, at := range p.shown[:min(sampled, len(p.shown))] {
			c.w = max(c.w, runewidth.StringWidth(p.body.at(at).cell(c.name, s)))
		}
		if c.w == 0 {
			continue
		}
		c.w = min(columnMax, max(c.w, runewidth.StringWidth(c.label)))
		if c.w+columnGap > room {
			continue
		}
		room -= c.w + columnGap
		out = append(out, c)
	}
	return out
}

// resultWidth is the room for what the last action did to a row.
func (p *Page) resultWidth() int {
	if p.choice.failed() == 0 {
		return len("waiting")
	}
	return min(resultMax, p.lastW/4)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal, lay := c.Area, c.Palette, p.layout()
	if !lay.ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "This page needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	x := r.X + lay.x
	if p.ask.alone() {
		c.Screen.DrawTruncated(x, r.Y+1, lay.w, p.ask.about().Title, pal.Text, pal.Bg, vt.AttrBold)
		for i, line := range lay.head {
			c.Screen.DrawTruncated(x, r.Y+2+i, lay.w, line, pal.TextDim, pal.Bg, 0)
		}
		return
	}
	if !p.ran {
		c.Screen.DrawTruncated(x, r.Y+1, lay.w, "Nothing was run yet. Actions such as List panes show their answer here.", pal.Muted, pal.Bg, 0)
		return
	}
	count := p.count(s)
	countX := x + lay.w - runewidth.StringWidth(count)
	c.Screen.DrawTruncated(x, r.Y+1, countX-x-2, p.answer.Title, pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawText(countX, r.Y+1, lay.w, count, pal.TextDim, pal.Bg, 0)
	for i, line := range lay.head {
		c.Screen.DrawTruncated(x, r.Y+2+i, lay.w, line, pal.TextDim, pal.Bg, 0)
	}
	if p.reading() {
		p.drawText(c, s, lay)
	} else {
		p.drawRows(c, s, lay)
	}
	if p.stripShown() {
		y := r.Y + lay.footer - stripLines
		p.strip.draw(c, x, y, p.target)
		p.drawVerdict(c, x, y+3, lay.w)
	}
	c.Screen.DrawTruncated(x, r.Y+lay.footer, lay.w, p.hint(s), pal.Muted, pal.Bg, 0)
}

func (p *Page) count(s page.Snapshot) string {
	at := p.answer.At.Local().Format("15:04")
	n := p.body.size()
	if n == 0 {
		return at
	}
	what := "row"
	if kind := p.body.kind(); kind != "" {
		what = strings.ReplaceAll(kind, "_", " ")
	}
	if n != 1 {
		if what += "s"; p.body.kind() != "" {
			if plural := schemaOf(p.body.kind(), s).Plural; plural != "" {
				what = strings.ToLower(plural)
			}
		}
	}
	text := fmt.Sprintf("%d %s · %s", n, what, at)
	if len(p.shown) != n {
		text = fmt.Sprintf("%d of %s", len(p.shown), text)
	}
	return text
}

func (p *Page) hint(s page.Snapshot) string {
	home := ""
	if _, name := p.home(s); name != "" {
		home = " · O all on " + name
	}
	run := " · N run again"
	if p.answer.Action == "" {
		run = "" // no action gave this
	} else if p.answer.Asks {
		run += " · V other values"
	}
	switch {
	case p.ask.isOpen():
		return "The form is for " + p.target + " · esc keeps the list"
	case p.choice.running() && !p.choice.stopping():
		return "esc stops the rest · it goes on when you leave this page"
	case p.view == viewRow || p.reading() && p.body.size() > 0:
		return "j/k scroll · y copy · esc back to the list"
	case p.reading():
		return "j/k scroll · / find · y copy" + run + " · esc back"
	}
	esc := " · esc back"
	if len(p.past) > 0 {
		esc = " · esc to " + p.past[len(p.past)-1].answer.Title
	}
	switch {
	case p.acting():
		return "h/l choose · enter run · tab back to the rows"
	case p.choice.size() > 0:
		esc = fmt.Sprintf(" · esc clears the %d selected", p.choice.size())
	}
	return "enter open · space select · tab actions · / find" + run + " · J as text" + home + esc
}

// drawVerdict says how the last action went, and why it did not work on the current row.
func (p *Page) drawVerdict(c page.Canvas, x, y, w int) {
	if !p.choice.ran() {
		return
	}
	text, fg := p.choice.verdict(), c.Palette.Emerald
	if p.choice.running() {
		fg = c.Palette.Cyan
	}
	if p.choice.failed() > 0 {
		fg = c.Palette.Crimson
		if r, ok := p.current(); ok {
			if did, _ := p.choice.resultOf(r.ref()); did.Failed() {
				text += " · this one: " + did.Err.Error()
			}
		}
	}
	c.Screen.DrawTruncated(x, y, w, text, fg, c.Palette.Bg, vt.AttrBold)
}

func (p *Page) drawText(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	lines := p.textLines(lay.w, pal)
	shown := min(lay.rows, len(lines)-p.scroll)
	match := p.search.Matcher(s, "")
	for i := range max(0, shown) {
		line, y := lines[p.scroll+i], r.Y+lay.top+i
		if spans := match.Spans(line.Text); len(spans) > 0 || p.view == viewText && p.body.isPlain() {
			searchbox.DrawHighlighted(c.Screen, r.X+lay.x, y, lay.w, line.Text, line.FG, pal.Bg, 0, spans, pal, p.search.HighlightEnabled(s))
			continue
		}
		line.Draw(c.Screen, r.X+lay.x, y, lay.w, pal.Bg, pal)
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y + lay.top, W: r.W, H: lay.rows}, Scope: "page", Kind: "text"})
	c.Screen.DrawScrollBadge(r.X+lay.x+lay.w, r.Y+lay.top-1, p.scroll, shown, len(lines), pal, pal.Bg)
}

func (p *Page) drawRows(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, right := r.X+lay.x, r.X+lay.x+lay.w
	used := 0
	for _, col := range p.columns {
		used += col.w + columnGap
	}
	resultW := 0
	if p.choice.ran() {
		resultW = p.resultWidth()
		used += resultW + columnGap
	}
	titleX := x + 1 + render.StarGutterWidth + markWidth
	titleW := right - titleX - used
	headY := r.Y + lay.top - 1
	c.Screen.DrawText(titleX, headY, titleW, "TITLE", pal.Muted, pal.Bg, vt.AttrBold)
	cx := titleX + titleW + columnGap
	if resultW > 0 {
		c.Screen.DrawText(cx, headY, resultW, "RESULT", pal.Muted, pal.Bg, vt.AttrBold)
		cx += resultW + columnGap
	}
	for _, col := range p.columns {
		c.Screen.DrawTruncated(cx, headY, col.w, strings.ToUpper(col.label), pal.Muted, pal.Bg, vt.AttrBold)
		cx += col.w + columnGap
	}
	if len(p.shown) == 0 {
		c.Screen.DrawTruncated(titleX, headY+1, lay.w-3, "No row has that in it. esc clears the search.", pal.Muted, pal.Bg, 0)
		return
	}
	match, highlight := p.search.Matcher(s, p.body.kind()), p.search.HighlightEnabled(s)
	cur, top := p.rows.At(len(p.shown)), p.rows.Top()
	shown := min(lay.rows, len(p.shown)-top)
	for i := range shown {
		row, y := p.body.at(p.shown[top+i]), r.Y+lay.top+i
		bg, attr := pal.Bg, vt.Attr(0)
		if top+i == cur {
			bg, attr = pal.SurfaceHi, vt.AttrBold
			if c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: lay.w, H: 1}, ' ', pal.Text, bg, 0)
			if c.Live {
				c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		if row.isRecord() {
			c.Screen.MarkRecord(row.record(), render.Rect{X: x, Y: y, W: lay.w, H: 1})
		}
		c.Screen.DrawStarGutter(x+1, y, row.isRecord() && s.Starred(row.record()), bg, pal)
		if row.isRecord() && p.choice.has(row.ref()) {
			c.Screen.DrawText(titleX-markWidth, y, markWidth, "●", pal.Cyan, bg, vt.AttrBold)
		} else if row.isRecord() && p.choice.size() > 0 {
			c.Screen.DrawText(titleX-markWidth, y, markWidth, "○", pal.Muted, bg, 0)
		}
		tx, fg := titleX, pal.Text
		if p.body.isTree() && p.search.Text() == "" && row.branch() != "" {
			tx = c.Screen.DrawText(tx, y, titleW/2, row.branch(), pal.Muted, bg, 0)
		}
		if row.isRecord() {
			icon, color := s.Style(row.record().Kind)
			c.Screen.DrawText(tx, y, 2, icon, pal.SemanticColor(color), bg, 0)
			tx += 2
		}
		title := row.name()
		if row.isGone() || row.record().BoolProp("archived") {
			fg = pal.Muted
		}
		searchbox.DrawHighlighted(c.Screen, tx, y, titleX+titleW-tx, title, fg, bg, attr, match.Spans(title), pal, highlight)
		cx := titleX + titleW + columnGap
		if resultW > 0 {
			text, resultFG := "", pal.Muted
			if did, ok := p.choice.resultOf(row.ref()); ok {
				text = did.Words()
				if did.Failed() {
					resultFG = pal.Crimson
				} else if did.Worked() {
					resultFG = pal.Emerald
				}
			}
			c.Screen.DrawTruncated(cx, y, resultW, text, resultFG, bg, 0)
			cx += resultW + columnGap
		}
		for _, col := range p.columns {
			text := row.cell(col.name, s)
			cellFG := pal.TextDim
			if rank(col) == 0 {
				cellFG = pal.StatusColor(text)
			}
			c.Screen.DrawTruncated(cx, y, col.w, text, cellFG, bg, 0)
			cx += col.w + columnGap
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: lay.w, H: 1}, Scope: "page", Kind: "row", ID: row.ref().String(), Index: top + i})
	}
	c.Screen.DrawScrollBadge(right, r.Y+lay.top-2, top, shown, len(p.shown), pal, pal.Bg)
}
