package onerelease

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/releasebook"
	"bright/internal/page/value"
	"bright/internal/page/whatsnew"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	headLines = 4 // above the first section
	footLines = 4 // an empty line, two about the row, and the keys
	labelW    = 10
)

func fits(w, h int) bool { return w >= 40 && h >= headLines+footLines+5 }

// columns are the edges that all sections share. detail has no width on a narrow page.
type columns struct {
	left, sign, title, value, detail, right int // the first cell, and right the one after the last
	titleW, valueW, detailW                 int
}

func columnsFor(x, w int) columns {
	c := columns{left: x + 2, right: x + w - 2}
	c.sign = c.left + render.StarGutterWidth
	c.title = c.sign + 2
	inner := c.right - c.title
	c.valueW = inner * 40 / 100
	if inner >= 104 {
		c.valueW, c.detailW = inner*28/100, inner*24/100
		c.detail = c.right - c.detailW
		inner -= c.detailW + 2
	}
	c.titleW = inner - c.valueW - 2
	c.value = c.title + c.titleW + 2
	return c
}

// forThings are the same edges for the things that What's new draws. Its values begin one cell before
// their text, since a choice has a coloured cell there.
func forThings(c columns) whatsnew.Columns {
	return whatsnew.Columns{
		Mark: c.sign, Title: c.title, TitleW: c.titleW - 1, Sign: c.value - 2, Value: c.value - 1, ValueW: c.valueW + 1,
		Detail: c.detail, DetailW: c.detailW, W: c.right - c.title,
	}
}

type drawing struct {
	on   page.Canvas
	s    page.Snapshot
	cols columns
}

func (d drawing) text(x, y, w int, text string, fg, bg vt.Color, attr vt.Attr) int {
	if w <= 0 || text == "" {
		return x
	}
	return d.on.Screen.DrawTruncated(x, y, w, text, fg, bg, attr)
}

func (d drawing) ends(y int, text string, fg, bg vt.Color) {
	w := render.StringWidth(text)
	d.text(d.cols.right-w, y, w, text, fg, bg, 0)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal, cols := c.Area, c.Palette, columnsFor(c.Area.X, c.Area.W)
	d := drawing{on: c, s: s, cols: cols}
	rel, ok := p.shown()
	switch {
	case !ok:
		d.text(r.X+2, r.Y+1, r.W-4, "This release is not there any more · esc all releases", pal.Muted, pal.Bg, 0)
		return
	case !fits(r.W, r.H):
		d.text(r.X, r.Y, r.W, "The page of a release needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	d.head(p.book, rel, p.rows)
	if far, ok := p.rows.progress(); ok {
		d.far(far, r.Y+headLines)
	}
	n := p.rows.size()
	top, cur := p.list.Top(), p.list.At(n)
	y, last := r.Y+p.rows.head(), top
	bottom := y + p.listRows()
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: y, W: r.W, H: bottom - y}, Scope: "page", Kind: "region", ID: "list"})
	for i := top; i < n; i++ {
		h := p.rows.height(i, i == top)
		if y+h > bottom {
			break
		}
		at, _ := p.rows.at(i)
		if h > 1 {
			d.heading(y+h-2, p.rows.heading(at.section()))
		}
		y += h
		d.line(&p.shelf, at, i, y-1, i == cur)
		last = i
	}
	if note := p.rows.below(); last == n-1 && y+1 < bottom {
		d.text(cols.sign, y+1, cols.right-cols.sign, note, pal.Muted, pal.Bg, 0)
	}
	c.Screen.DrawScrollBadge(cols.right, r.Y+2, top, last-top+1, n, pal, pal.Bg)
	if n == 0 && s.Search() != "" {
		d.text(cols.left, r.Y+p.rows.head(), r.W-4, "Nothing in it has “"+s.Search()+"” in its name", pal.Muted, pal.Bg, 0)
	}
	d.foot(p.foot(s))
}

// foot is what the row in focus is about, and the keys that work on it.
func (p *Page) foot(s page.Snapshot) (about, keys string) {
	r, _ := p.current()
	about = r.says()
	switch r.on() {
	case onThing:
		about, keys = p.shelf.About(s, r.ofThing(), forThings(p.cols()))
	case onChange:
		rec, _ := r.record()
		_, keys = whatsnew.AboutChange(s, rec)
	case onMore:
		keys = "enter show or fold them"
	case onStep:
		keys = "enter open the run · v its agent"
	case onBranch:
		if keys = "enter open the branch"; r.goesBack(p.book) {
			keys += " · b give it back"
		}
	case onTry, onSource:
		keys = "enter open"
	}
	if keys != "" {
		keys += " · "
	}
	return about, keys + "{ } sections · J K older and newer · esc all releases"
}

func (d drawing) foot(about, keys string) {
	r, pal := d.on.Area, d.on.Palette
	w := d.cols.right - d.cols.left
	whatsnew.DrawAbout(d.on, d.s, d.cols.left, r.Y+r.H-footLines+1, w, 2, about)
	d.text(d.cols.left, r.Y+r.H-1, w, keys, pal.Muted, pal.Bg, 0)
}

// head is the version, how it stands, what it is about, and the versions beside it.
func (d drawing) head(book *releasebook.Book, rel releasebook.Release, l rows) {
	pal, y, right := d.on.Palette, d.on.Area.Y+1, d.cols.right
	for _, side := range []struct {
		key  string
		step int
	}{{"K", -1}, {"J", 1}} {
		o, ok := book.Beside(rel, side.step)
		if !ok {
			continue
		}
		text := side.key + " " + o.Version()
		w := render.StringWidth(text)
		right -= w
		d.text(right, y, w, text, pal.Muted, pal.Bg, 0)
		d.on.Screen.AddHit(render.HitZone{Rect: render.Rect{X: right, Y: y, W: w, H: 1}, Scope: "page", Kind: "beside", ID: o.ID()})
		right -= 3
	}
	x := d.text(d.cols.left, y, right-d.cols.left, rel.Version(), pal.Cyan, pal.Bg, vt.AttrBold) + 2
	state, in := stands(rel, d.s.Now())
	attr := vt.AttrBold
	if rel.Out() {
		attr = 0
	}
	x = d.text(x, y, right-x, state, in.color(pal), pal.Bg, attr) + 2
	d.text(x, y, right-x, rel.Brought(), pal.Text, pal.Bg, vt.AttrBold)

	facts := []string{book.Repo(rel.RepoID())}
	if v := book.Since(rel); v != "" {
		facts = append(facts, "since "+v)
	}
	facts = append(facts, here(book, rel, d.s.Now()))
	if why := book.WhyWaits(rel); !rel.Out() && why != "" && rel.State() != domain.ReleaseAtWork {
		facts = append(facts, why)
	}
	if l.brings() {
		facts = append(facts, "+ new  ~ changed  − gone  ≠ not default  "+value.DefaultSign+" default")
	}
	line := strings.Join(notEmpty(facts), " · ")
	d.text(d.cols.left, y+1, d.cols.right-d.cols.left-12, line, pal.Muted, pal.Bg, 0)
}

func notEmpty(all []string) []string {
	var out []string
	for _, text := range all {
		if text != "" {
			out = append(out, text)
		}
	}
	return out
}

// stands is the state of a release in words.
func stands(rel releasebook.Release, now time.Time) (string, tone) {
	switch rel.State() {
	case domain.ReleaseOut:
		return "out " + day(rel.At(), now), good
	case domain.ReleaseAtWork:
		return "at work · " + releasebook.Nth(max(1, rel.Tries())) + " try", busy
	case domain.ReleaseWaits:
		return "not out · waits for the next try", yours
	case domain.ReleaseGivenUp:
		return "given up", muted
	}
	return "planned", next
}

func day(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "today " + at.Format("15:04")
	}
	if at.Year() == now.Year() {
		return at.Format("2 January 15:04")
	}
	return at.Format("2 January 2006")
}

// here says what this machine had of a release, or when its work began.
func here(book *releasebook.Book, rel releasebook.Release, now time.Time) string {
	if rel.State() == domain.ReleaseAtWork {
		return "began " + rel.Record().CreatedAt.Local().Format("15:04")
	}
	installed := ""
	if at := domain.EntryTime(rel.Record(), "installedAt"); !at.IsZero() {
		if installed = "installed " + day(at, now); at.Local().Format(time.DateOnly) == rel.At().Local().Format(time.DateOnly) {
			installed = "installed " + at.Local().Format("15:04")
		}
	}
	ran, still, known := book.RanHere(rel)
	switch {
	case known && still:
		return strings.TrimPrefix(installed+", runs here now", ", ")
	case known && ran < time.Minute:
		return "ran here for under a minute"
	case known:
		return "ran here for " + domain.ShortAge(ran)
	}
	return installed
}

// far is how far the release at work is.
func (d drawing) far(far releasebook.Progress, y int) {
	pal := d.on.Palette
	w := d.cols.value - 2 - d.cols.left
	unit, gap := render.SegmentUnit(len(far.Steps()), w)
	d.on.Screen.DrawSegmentBar(d.cols.left, y, w, unit, gap, far.Segments(pal), pal.Bg)
	text, fg := fmt.Sprintf("%d of %d · %s", far.Done(), len(far.Steps()), far.Now()), pal.Amber
	if far.Waits() {
		text, fg = text+": waits for you", pal.Orange
	}
	d.text(d.cols.value, y, d.cols.right-d.cols.value, text, fg, pal.Bg, 0)
}

func (d drawing) heading(y int, h heading) {
	pal := d.on.Palette
	at := d.text(d.cols.sign, y, d.cols.right-d.cols.sign, h.Title, pal.Cyan, pal.Bg, vt.AttrBold)
	at = d.text(at+2, y, d.cols.right-at-2, h.Count, pal.Muted, pal.Bg, 0)
	d.text(at+2, y, d.cols.right-at-2, h.Note, pal.Muted, pal.Bg, 0)
	d.text(d.cols.value, y, d.cols.valueW, h.Value, pal.Muted, pal.Bg, 0)
	d.ends(y, h.End, pal.Muted, pal.Bg)
}

func (d drawing) back(y int, focused bool) vt.Color {
	pal, c := d.on.Palette, d.cols
	if !focused {
		return pal.Bg
	}
	area := render.Rect{X: c.left, Y: y, W: c.right - c.left, H: 1}
	if !d.on.Live {
		d.on.Screen.FillRect(area, ' ', pal.Text, pal.Surface, 0)
		return pal.Surface
	}
	d.on.Screen.FillRect(area, ' ', pal.Text, pal.FocusBg, 0)
	d.on.Screen.SetCell(c.left-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
	return pal.FocusBg
}

// line draws a row of the page. The things that it brought are on the shelf.
func (d drawing) line(shelf *whatsnew.Shelf, r row, i, y int, focused bool) {
	bg := d.back(y, focused)
	area := render.Rect{X: d.cols.left, Y: y, W: d.cols.right - d.cols.left, H: 1}
	d.on.Screen.AddHit(render.HitZone{Rect: area, Scope: "page", Kind: "row", Index: i})
	if rec, ok := r.record(); ok && r.on() != onStep {
		d.on.Screen.MarkRecord(rec, area)
		d.on.Screen.DrawStarGutter(d.cols.left, y, d.s.Starred(rec), bg, d.on.Palette)
	}
	switch r.on() {
	case onThing:
		shelf.Draw(d.on, d.s, forThings(d.cols), r.ofThing(), y, bg, focused)
	case onChange:
		rec, _ := r.record()
		whatsnew.DrawChange(d.on, d.s, forThings(d.cols), rec, y, bg)
	default:
		d.row(r.look(), y, bg)
	}
}

func (d drawing) row(at look, y int, bg vt.Color) {
	c, pal := d.cols, d.on.Palette
	d.text(c.sign, y, 1, at.Sign, at.SignIn.color(pal), bg, vt.AttrBold)
	right := c.right
	if at.End != "" {
		d.ends(y, at.End, at.EndIn.color(pal), bg)
		right -= render.StringWidth(at.End) + 2
	}
	x, titleW := c.title, c.titleW
	if at.Label != "" {
		d.text(x, y, labelW-1, at.Label, pal.Muted, bg, 0)
		x, titleW = x+labelW, titleW-labelW
	}
	val, detail := at.Value, at.Detail
	if val == "" && detail == "" && at.End == "" { // nothing stands beside it
		titleW = c.right - x
	}
	d.text(x, y, titleW, at.Title, at.TitleIn.color(pal), bg, 0)
	if val == "" || c.detailW == 0 && detail != "" { // one column for both
		if val != "" {
			val += " · "
		}
		val, detail = val+detail, ""
	}
	valueW := right - c.value
	if detail != "" {
		valueW = c.valueW
		d.text(c.detail, y, right-c.detail, detail, pal.Muted, bg, 0)
	}
	in := at.ValueIn
	if at.Value == "" {
		in = muted
	}
	d.text(c.value, y, valueW, val, in.color(pal), bg, 0)
}
