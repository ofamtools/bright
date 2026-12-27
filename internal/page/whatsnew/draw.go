package whatsnew

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	headLines = 4 // title, hint, a blank line and the column names
	colGap    = 2
	labelW    = 11 // the section names of an open entry
)

// LeastRows is the height below which there is no list.
const LeastRows = headLines + 4

// layout is how many list lines fit.
type layout struct{ rows int }

func layoutFor(w, h int) (layout, bool) {
	if w < 40 || h < LeastRows {
		return layout{}, false
	}
	return layout{rows: h - headLines - 1}, true
}

// columns says where each cell of a row starts. A column with width 0 is left out.
type columns struct {
	mark, change, feature, steps, state int
	changeW, featureW, stepsW, stateW   int
}

func columnsFor(x, w, stateW int) columns {
	c := columns{stepsW: 5, stateW: stateW}
	switch {
	case w >= 150:
		c.featureW = 28
	case w >= 100:
		c.featureW = 22
	case w < 56:
		c.stepsW = 0
	}
	c.mark = x
	c.change = x + 2
	c.changeW = w - 2
	for _, width := range []int{c.featureW, c.stepsW, c.stateW} {
		if width > 0 {
			c.changeW -= width + colGap
		}
	}
	c.changeW = max(8, c.changeW)
	at := c.change + c.changeW + colGap
	next := func(width int) int {
		here := at
		if width > 0 {
			at += width + colGap
		}
		return here
	}
	c.feature, c.steps, c.state = next(c.featureW), next(c.stepsW), next(c.stateW)
	return c
}

// entrySize is the room of an open entry on a page of w by h cells: how wide it is, how wide
// its text is and how many lines of it fit. A wide page keeps the list beside it.
func entrySize(w, h int) (width, textW, bodyH int) {
	width = w
	if w >= 110 {
		width = w * 58 / 100
	}
	return width, width - 4 - labelW, h - headLines - 3
}

// stateLook is the mark, the word and the colour of a state.
func stateLook(state string, pal render.Palette) (rune, string, vt.Color) {
	switch state {
	case domain.ChangeWorks:
		return '✔', "works", pal.Emerald
	case domain.ChangeBroken:
		return '✖', "broken", pal.Rose
	case domain.ChangeSeen:
		return '·', "seen", pal.Muted
	}
	return '●', "new", pal.Sky
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if p.release.shown() {
		p.drawRelease(c, s)
		return
	}
	lay, ok := layoutFor(r.W, r.H)
	if !ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "What's new needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	x, w := r.X+3, r.W-6
	recs, win := p.entries(s), windowOf(s)
	if p.inside { // About has a margin of its own, and its key there is u
		x, w, win = r.X+1, r.W-2, win.updatedBy("u")
	}
	p.drawHead(c, s, x, r.Y+1, w, win)
	listY := r.Y + headLines
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: listY, W: r.W, H: lay.rows}, Scope: p.scope(), Kind: "region", ID: "list"})
	if len(recs) == 0 {
		text := "No entries yet. Bright makes them from the changelog when a new version starts."
		if p.onlyToTry {
			text = "Nothing new and nothing broken. tab shows every entry."
		} else if p.search(s) != "" {
			text = "No entry matches the search. esc clears it."
		}
		c.Screen.DrawTruncated(x, listY+1, w, text, pal.Muted, pal.Bg, 0)
		return
	}

	inner := x + render.StarGutterWidth
	border, stateW := win.border(recs), 6
	if border >= 0 && w >= 56 {
		stateW = len("after update")
	}
	newer := win.coming(recs)
	cols := columnsFor(inner, w-render.StarGutterWidth, stateW)
	head := func(at, width int, text string) {
		if width > 0 {
			c.Screen.DrawTruncated(at, listY-1, width, text, pal.Muted, pal.Bg, 0)
		}
	}
	head(cols.change, cols.changeW, "CHANGE")
	head(cols.feature, cols.featureW, "FEATURE")
	head(cols.steps, cols.stepsW, "STEPS")
	head(cols.state, cols.stateW, "STATE")

	cur, top := p.cursor.At(len(recs)), p.cursor.Top()
	y, bottom, drawn := listY, listY+lay.rows, 0
	for i := top; i < len(recs); i++ {
		height := rowHeight(recs, border, i, i == top)
		if y+height > bottom {
			break
		}
		if height > 1 {
			y += height - 2
			if i == border {
				win.drawBorder(c, y-min(2, height-2), newer)
			}
			p.drawVersion(c, s, recs, i, inner, y, w-render.StarGutterWidth, win)
			y++
		}
		p.drawRow(c, s, render.Rect{X: x, Y: y, W: w, H: 1}, cols, recs[i], i, i == cur && c.Live && !p.open, i == cur && p.open, win)
		y++
		drawn++
	}
	if border == len(recs) && top+drawn == len(recs) && y+1 < bottom {
		win.drawBorder(c, y+1, newer) // the filter left nothing that this window has
	}
	c.Screen.DrawScrollBadge(x+w, listY-2, top, drawn, len(recs), pal, pal.Bg)
	if p.open {
		dw, _, _ := entrySize(r.W, r.H)
		area := render.Rect{X: r.X + r.W - dw, Y: listY - 1, W: dw, H: lay.rows + 2}
		p.drawEntry(c, s, area, recs[cur], win)
	}
}

// drawHead shows the name of the page, how much is new and which entries are listed.
func (p *Page) drawHead(c page.Canvas, s page.Snapshot, x, y, w int, win window) {
	pal := c.Palette
	fresh, broken, all := 0, 0, 0
	for _, rec := range changesIn(s, "") {
		all++
		switch stateOf(rec) {
		case domain.ChangeNew:
			fresh++
		case domain.ChangeBroken:
			broken++
		}
	}
	left := x
	if !c.Tabbed && !p.inside { // the tab line or About says it already
		left = c.Screen.DrawText(x, y, w, "What's new", pal.Text, pal.Bg, vt.AttrBold) + 3
	}
	left = c.Screen.DrawFilterChip(left, y, x+w, fmt.Sprintf("All %d", all), !p.onlyToTry, pal)
	left = c.Screen.DrawFilterChip(left, y, x+w, fmt.Sprintf("New and broken %d", fresh+broken), p.onlyToTry, pal)
	if broken > 0 && left < x+w-12 {
		c.Screen.DrawTruncated(left+1, y, x+w-left-1, fmt.Sprintf("✖ %d broken", broken), pal.Rose, pal.Bg, 0)
	}
	if win.known() {
		newer := win.coming(changesIn(s, ""))
		for _, sign := range []string{win.sign(newer, true), win.sign(newer, false)} {
			if at := x + w - utf8.RuneCountInString(sign); at > left+14 {
				c.Screen.DrawText(at, y, x+w-at, sign, pal.Muted, pal.Bg, 0)
				break
			}
		}
	}
	release := ""
	if _, ok := releasesOn(s); ok {
		release = " · l its release"
	}
	hint := "enter opens an entry" + release + " · t takes you there · w works · b broken · tab new and broken only"
	if p.open {
		again := " · u new again"
		if p.inside {
			again = "" // u updates there
		}
		hint = "enter takes you there · j k next and previous · w works · b broken" + again + " · S its setting · esc list"
	}
	c.Screen.DrawTruncated(x, y+1, w, hint, pal.Muted, pal.Bg, 0)
}

// drawVersion is the heading of a release: its version, its day and how much of it is new.
func (p *Page) drawVersion(c page.Canvas, s page.Snapshot, recs []domain.Record, i, x, y, w int, win window) {
	pal := c.Palette
	rec := recs[i]
	version := rec.StringProp("version")
	n, fresh := 0, 0
	for _, other := range recs[i:] {
		if other.StringProp("version") != version {
			break
		}
		n++
		if stateOf(other) == domain.ChangeNew {
			fresh++
		}
	}
	if win.newer(version) {
		fresh = 0
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: p.scope(), Kind: "version", ID: version})
	at := win.drawVersion(c, x, y, x+w, version, pal.Cyan, vt.AttrBold)
	if win.runs(version) {
		at = drawHere(c, at, y, x+w) + 1
	}
	at = c.Screen.DrawText(at, y, x+w-at, rec.StringProp("releasedAt"), pal.Muted, pal.Bg, 0) + 2
	if fresh > 0 {
		at = c.Screen.DrawText(at, y, x+w-at, fmt.Sprintf("%d new", fresh), pal.Sky, pal.Bg, vt.AttrBold) + 2
	}
	if at < x+w-10 {
		drawRich(c, s, at, y, x+w-at, rec.StringProp("release"), pal.TextDim, pal.Bg)
	}
}

func (p *Page) drawRow(c page.Canvas, s page.Snapshot, r render.Rect, cols columns, rec domain.Record, i int, selected, opened bool, win window) {
	pal, bg, y := c.Palette, c.Palette.Bg, r.Y
	if selected {
		bg = pal.FocusBg
		c.Screen.FillRect(render.Rect{X: r.X - 1, Y: y, W: r.W + 2, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(r.X-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	} else if opened {
		bg = pal.SurfaceHi // the row of the open entry
		c.Screen.FillRect(render.Rect{X: r.X - 1, Y: y, W: r.W + 2, H: 1}, ' ', pal.Text, bg, 0)
	}
	starred := s.Starred(rec)
	c.Screen.DrawStarGutter(r.X, y, starred, bg, pal)
	state := stateOf(rec)
	mark, word, col := win.look(rec, pal)
	if !selected {
		win.drawBar(c, r.X-1, y, rec.StringProp("version"), bg)
	}
	c.Screen.SetCell(cols.mark, y, vt.Cell{Rune: mark, FG: col, BG: bg, Width: 1})
	// New entries stand out; what has been seen steps back.
	fg, attr := pal.TextDim, vt.Attr(0)
	switch {
	case win.afterUpdate(rec) && win.highlight:
		fg = pal.Text
	case win.afterUpdate(rec):
		fg = pal.Muted
	case state == domain.ChangeNew:
		fg, attr = pal.Text, vt.AttrBold
	}
	fg, attr = render.StarredText(starred, fg, attr, pal)
	c.Screen.DrawTruncated(cols.change, y, cols.changeW, said(s, rec, rec.Title()), fg, bg, attr)
	if cols.featureW > 0 {
		c.Screen.DrawTruncated(cols.feature, y, cols.featureW, rec.StringProp("feature"), pal.TextDim, bg, 0)
	}
	if cols.stepsW > 0 {
		steps := "–"
		if n := len(domain.ChangeSteps(rec.StringProp("steps"))); n > 0 {
			steps = fmt.Sprint(n)
		}
		c.Screen.DrawTruncated(cols.steps+cols.stepsW-utf8.RuneCountInString(steps), y, cols.stepsW, steps, pal.TextDim, bg, 0)
	}
	c.Screen.DrawTruncated(cols.state, y, cols.stateW, word, col, bg, 0)
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X - 1, Y: y, W: r.W + 2, H: 1}, Scope: p.scope(), Kind: "row", ID: rec.ID, Index: i})
}

// line is one line of an open entry: a section name, a key or mark, and text.
type line struct {
	label, lead, text string
	leadFG, fg        vt.Color
	bold              bool
}

// said is a text of an entry with the keys that open its pages now.
func said(s page.Snapshot, rec domain.Record, text string) string {
	if w, ok := s.(page.PageWords); ok {
		return w.WithPageKeys(rec.StringProp("version"), text)
	}
	return text
}

// entryLines is an open entry from top to bottom, wrapped to width cells of text.
func entryLines(s page.Snapshot, rec domain.Record, width int, pal render.Palette) []line {
	var out []line
	section := func(label, text string, fg vt.Color) {
		for i, part := range wrapRich(text, width) {
			l := line{text: part, fg: fg}
			if i == 0 {
				l.label = label
			}
			out = append(out, l)
		}
		if strings.TrimSpace(text) != "" {
			out = append(out, line{})
		}
	}
	section("CHANGED", said(s, rec, rec.StringProp("changed")), pal.Text)
	section("GET THERE", said(s, rec, rec.StringProp("where")), pal.Text)
	steps := domain.ChangeSteps(rec.StringProp("steps"))
	if w, ok := s.(page.PageWords); ok {
		steps = w.StepsWithPageKeys(rec.StringProp("version"), steps)
	}
	keyW := 0
	for _, st := range steps {
		keyW = max(keyW, utf8.RuneCountInString(st.Key))
	}
	keyW = min(keyW, 14)
	for i, st := range steps {
		parts := wrapRich(st.Does, width-keyW-2)
		for j, part := range parts {
			l := line{text: part, fg: pal.Text, leadFG: pal.Amber}
			if j == 0 {
				l.lead = fmt.Sprintf("%-*s", keyW, st.Key)
				if st.Key == "" {
					l.lead = fmt.Sprintf("%-*s", keyW, "·")
					l.leadFG = pal.Muted
				}
			} else {
				l.lead = strings.Repeat(" ", keyW)
			}
			if i == 0 && j == 0 {
				l.label = fmt.Sprintf("STEPS %d", len(steps))
			}
			out = append(out, l)
		}
	}
	if len(steps) > 0 {
		out = append(out, line{})
	}
	look := "LOOK FOR"
	if len(steps) == 0 {
		look = "LOOK AT" // nothing to press: this is what to look at instead
	}
	section(look, said(s, rec, rec.StringProp("look")), pal.Text)
	section("EXPECT", said(s, rec, rec.StringProp("expect")), pal.Text)
	if id := rec.StringProp("setting"); id != "" {
		section("TURN OFF", "`"+id+"` · S opens it", pal.TextDim)
	}
	section("NOTE", rec.StringProp("note"), pal.Amber)
	if id := rec.StringProp("taskId"); id != "" {
		section("TASK", s.TaskTitle(id), pal.Text)
	}
	release := strings.TrimSpace(rec.StringProp("version") + " · " + rec.StringProp("releasedAt"))
	if f := rec.StringProp("feature"); f != "" {
		release += " · " + f
	}
	section("RELEASE", release, pal.TextDim)
	return out
}

// drawEntry draws the open entry over the list, or over its right part.
func (p *Page) drawEntry(c page.Canvas, s page.Snapshot, r render.Rect, rec domain.Record, win window) {
	pal, bg := c.Palette, c.Palette.Surface
	c.Screen.FillRect(r, ' ', pal.Text, bg, 0)
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: p.scope(), Kind: "entry", ID: rec.ID})
	x, w := r.X+2, r.W-4
	mark, word, col := win.look(rec, pal)
	at := c.Screen.DrawBadge(x, r.Y, x+w, string(mark)+" "+strings.ToUpper(word), pal.Bg, col, true) + 1
	if c.Live {
		c.Screen.SetCell(r.X, r.Y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	c.Screen.DrawTruncated(at, r.Y, x+w-at, rec.StringProp("version")+" · "+rec.StringProp("feature"), pal.TextDim, bg, 0)

	_, textW, bodyH := entrySize(c.Area.W, c.Area.H)
	lines := entryLines(s, rec, textW, pal)
	body := render.Rect{X: x, Y: r.Y + 2, W: w, H: bodyH}
	top := max(0, min(p.scroll, len(lines)-body.H))
	for i := top; i < len(lines) && i-top < body.H; i++ {
		l, y := lines[i], body.Y+i-top
		if l.label != "" {
			c.Screen.DrawTruncated(x, y, labelW-1, l.label, pal.Muted, bg, vt.AttrBold)
		}
		tx := x + labelW
		if l.lead != "" {
			tx = c.Screen.DrawText(tx, y, w-labelW, l.lead, l.leadFG, bg, vt.AttrBold) + 2
		}
		drawRich(c, s, tx, y, x+w-tx, l.text, l.fg, bg)
	}
	foot := "enter or t: take me there"
	if win.newer(rec.StringProp("version")) {
		foot = win.updateHint()
	} else if rec.StringProp("open") == "" {
		foot = "This change has no page of its own"
	}
	if len(lines) > body.H {
		foot += " · J K scroll"
	}
	c.Screen.DrawTruncated(x, r.Y+r.H-1, w, foot, pal.Muted, bg, 0)
}

// drawRich draws a text of the changelog, with its key terms in colour unless a setting says no.
func drawRich(c page.Canvas, s page.Snapshot, x, y, w int, text string, fg, bg vt.Color) {
	if s.Flag("ui.changelog_rich_terms", true) {
		c.Screen.DrawRichText(x, y, w, text, fg, bg, c.Palette)
		return
	}
	c.Screen.DrawTruncated(x, y, w, render.StripRichMarkup(text), fg, bg, 0)
}

// richWords cuts text at spaces, but never inside a [[Key Term]] or `code`: those stay whole.
func richWords(text string) []string {
	var out []string
	start, inCode, inTerm := -1, false, false
	for i, r := range text {
		switch {
		case r == '`' && !inTerm:
			inCode = !inCode
		case !inCode && strings.HasPrefix(text[i:], "[["):
			inTerm = true
		case !inCode && strings.HasPrefix(text[i:], "]]"):
			inTerm = false
		}
		if unicode.IsSpace(r) && !inCode && !inTerm {
			if start >= 0 {
				out = append(out, text[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, text[start:])
	}
	return out
}

// wrapRich breaks changelog text into lines of width cells without cutting a key term or code.
func wrapRich(text string, width int) []string {
	width = max(width, 8)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line, used := "", 0
		for _, word := range richWords(para) {
			n := utf8.RuneCountInString(render.StripRichMarkup(word))
			if used > 0 && used+1+n > width {
				out = append(out, line)
				line, used = "", 0
			}
			if used > 0 {
				line += " "
				used++
			}
			line += word
			used += n
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
