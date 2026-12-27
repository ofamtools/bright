package releases

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/releasebook"
	"bright/internal/render"
	"bright/internal/vt"
)

// columns are where each part of a row stands. A column without room for it has the width 0.
type columns struct {
	version, brought, branches, tries, news, mac, out int // the first cell
	broughtW, branchesW, triesW, newsW, macW, outW    int
	noteW                                             int // from branches up to this Mac
}

const (
	versionW = 9
	gapW     = 2
)

func columnsFor(x, w int) columns {
	c := columns{version: x + render.StarGutterWidth + 2, branchesW: 16, outW: 6}
	if w >= 118 {
		c.newsW = 18
	}
	if w >= 90 {
		c.triesW, c.macW = 5, 13
	}
	c.brought = c.version + versionW + 1
	at := x + w
	put := func(width int) int {
		if width == 0 {
			return at
		}
		at -= width
		first := at
		at -= gapW
		return first
	}
	c.out, c.mac, c.news, c.tries = put(c.outW), put(c.macW), put(c.newsW), put(c.triesW)
	c.branches = put(c.branchesW)
	c.broughtW = max(8, at-c.brought)
	c.noteW = c.mac - gapW - c.branches
	if c.macW == 0 {
		c.noteW = c.out - gapW - c.branches
	}
	return c
}

type drawing struct {
	on   page.Canvas
	cols columns
	now  time.Time
	x, w int
	book *releasebook.Book
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	gap := gapAbove(c.Area.H)
	c.Area.Y, c.Area.H = c.Area.Y+gap, c.Area.H-gap
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Releases needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	x, w := r.X+2, r.W-4
	d := drawing{on: c, cols: columnsFor(x, w), now: s.Now(), x: x, w: w, book: p.book}
	name := ""
	if p.repo != "" {
		name = p.repoName(p.repo)
	}
	d.head(r.Y, name, p.rows)
	n := p.rows.size()
	if n == 0 {
		text := "There is no release yet. A queue that releases a repo writes them down."
		if s.Search() != "" {
			text = "No release has “" + s.Search() + "” in it."
		}
		c.Screen.DrawTruncated(x, r.Y+2, w, text, pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(x, r.Y+r.H-1, w, "/ find · f repo", pal.Muted, pal.Bg, 0)
		return
	}
	d.names(r.Y + 2)
	top, cur := p.list.Top(), p.list.At(n)
	y, bottom, last := r.Y+3, r.Y+3+p.listRows(), top
	for i := top; i < n && y < bottom; i++ {
		at, _ := p.rows.at(i)
		if p.rows.begins(i) {
			if i != top {
				y++
			}
			if at.section() != earlier && y < bottom {
				d.heading(y, at.section(), p.rows.count(at.section()))
				y++
			}
		}
		if y+at.lines() > bottom {
			break
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: at.lines()}, Scope: "page", Kind: "row", Index: i})
		d.row(at, y, i == cur, p.rows, p.open[earlier] || s.Search() != "")
		y += at.lines()
		last = i
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, last-top+1, n, pal, pal.Bg)
	c.Screen.DrawTruncated(x, r.Y+r.H-1, w, p.hint(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hint() string {
	r, _ := p.current()
	_, isBranch := r.ofBranch()
	_, isRelease := r.release()
	out := "enter open the release · space what is in it"
	switch {
	case r.inside():
		out = "enter open the branch · h back to the release"
	case isBranch:
		out = "enter open the branch"
	case !isRelease:
		out = "enter show or fold them"
	case p.open[r.id()]:
		out = "enter open the release · space close"
	}
	if out += " · / find"; len(p.book.Repos()) > 1 {
		out += " · f other repos"
	}
	return out
}

func (d drawing) head(y int, name string, l rows) {
	pal := d.on.Palette
	end := d.x + d.w - render.StringWidth(name)
	d.on.Screen.DrawText(end, y, d.x+d.w-end, name, pal.TextDim, pal.Bg, 0)
	at := d.x
	put := func(text string, fg vt.Color, attr vt.Attr) {
		if at > d.x {
			at = d.on.Screen.DrawText(at, y, max(0, end-2-at), " · ", pal.Muted, pal.Bg, 0)
		}
		at = d.on.Screen.DrawTruncated(at, y, max(0, end-2-at), text, fg, pal.Bg, attr)
	}
	if n := l.count(atWork); n > 0 {
		put(fmt.Sprintf("%d at work", n), pal.Amber, vt.AttrBold)
	} else {
		put("None is at work", pal.TextDim, 0)
	}
	if n := l.branchesNotOut(); n > 0 {
		put(plural(n, "branch is", "branches are")+" not out yet", pal.Orange, vt.AttrBold)
	}
	put(fmt.Sprintf("%d out today", l.count(outToday)), pal.TextDim, 0)
}

// branchesNotOut leaves out the release that waits with them.
func (l rows) branchesNotOut() int {
	n := 0
	for _, r := range l.all {
		if _, ok := r.ofBranch(); ok {
			n++
		}
	}
	return n
}

func (d drawing) names(y int) {
	c, pal := d.cols, d.on.Palette
	put := func(x, w int, text string) { d.on.Screen.DrawTruncated(x, y, w, text, pal.Muted, pal.Bg, 0) }
	put(c.version, versionW, "VERSION")
	put(c.brought, c.broughtW, "WHAT IT BROUGHT")
	put(c.branches, c.branchesW, "BRANCHES")
	put(c.tries, c.triesW, "TRIES")
	put(c.news, c.newsW, "NEW IN IT")
	put(c.mac, c.macW, "THIS MAC")
	put(c.out, c.outW, "   OUT")
}

func (d drawing) heading(y int, title string, n int) {
	end := d.on.Screen.DrawText(d.x, y, d.w, title, d.on.Palette.Cyan, d.on.Palette.Bg, vt.AttrBold)
	more := fmt.Sprint(n)
	if title == notOut {
		more += "  handed in, and in no version"
	}
	d.on.Screen.DrawTruncated(end+2, y, d.x+d.w-end-2, more, d.on.Palette.Muted, d.on.Palette.Bg, 0)
}

func (d drawing) back(y, h int, focused bool) vt.Color {
	pal := d.on.Palette
	switch {
	case !focused:
		return pal.Bg
	case !d.on.Live:
		d.on.Screen.FillRect(render.Rect{X: d.x, Y: y, W: d.w, H: h}, ' ', pal.Text, pal.Surface, 0)
		return pal.Surface
	}
	d.on.Screen.FillRect(render.Rect{X: d.x, Y: y, W: d.w, H: h}, ' ', pal.Text, pal.FocusBg, 0)
	for i := range h {
		d.on.Screen.SetCell(d.x-1, y+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
	}
	return pal.FocusBg
}

func (d drawing) row(r row, y int, focused bool, l rows, opened bool) {
	bg := d.back(y, r.lines(), focused)
	rec, ok := r.record()
	if !ok {
		d.earlier(y, bg, l, opened)
		return
	}
	starred := rec.BoolProp("starred")
	d.on.Screen.MarkRecord(rec, render.Rect{X: d.x, Y: y, W: d.w, H: r.lines()})
	d.on.Screen.DrawStarGutter(d.x, y, starred, bg, d.on.Palette)
	fg, attr := render.StarredText(starred, d.on.Palette.Text, 0, d.on.Palette)
	if r.inside() {
		d.part(r, y, bg)
	} else if h, ok := r.ofBranch(); ok {
		d.branch(h, y, bg, fg, attr)
	} else {
		d.release(r, y, bg, fg, attr)
	}
}

func (d drawing) earlier(y int, bg vt.Color, l rows, opened bool) {
	pal, fold := d.on.Palette, "▸"
	if opened {
		fold = "▾"
	}
	d.on.Screen.DrawText(d.x+render.StarGutterWidth, y, 1, fold, pal.Muted, bg, 0)
	end := d.on.Screen.DrawText(d.cols.version, y, d.w, earlier, pal.Cyan, bg, vt.AttrBold)
	text := plural(l.count(earlier), "release", "releases") + ", since " + l.oldest().Local().Format("2 January")
	d.on.Screen.DrawTruncated(end+2, y, d.x+d.w-end-2, text, pal.Muted, bg, 0)
}

func (d drawing) sign(y int, sign string, fg, bg vt.Color) {
	d.on.Screen.DrawText(d.x+render.StarGutterWidth, y, 1, sign, fg, bg, vt.AttrBold)
}

// ends writes the time at the end of a row.
func (d drawing) ends(y int, text string, bg vt.Color) {
	d.on.Screen.DrawText(d.cols.out, y, d.cols.outW, fmt.Sprintf("%*s", d.cols.outW, text), d.on.Palette.TextDim, bg, 0)
}

func (d drawing) release(r row, y int, bg, fg vt.Color, attr vt.Attr) {
	c, pal := d.cols, d.on.Palette
	rel, _ := r.release()
	sign, col := "✓", pal.Emerald
	switch rel.State() {
	case domain.ReleaseAtWork:
		sign, col = "●", pal.Amber
	case domain.ReleaseGivenUp:
		sign, col = "–", pal.Zinc
	case domain.ReleasePlanned, domain.ReleaseWaits:
		sign, col = "◷", pal.Blue
	}
	d.sign(y, sign, col, bg)
	d.on.Screen.DrawTruncated(c.version, y, versionW, rel.Version(), fg, bg, attr|vt.AttrBold)
	d.on.Screen.DrawTruncated(c.brought, y, c.broughtW, rel.Brought(), fg, bg, attr)
	if r.section() == notOut {
		why := "it is planned"
		if rel.State() == domain.ReleaseWaits {
			why = "tried " + plural(max(1, rel.Tries()), "time", "times")
			if reason := rel.Reason(); reason != "" {
				why += ": " + reason
			}
		}
		d.on.Screen.DrawTruncated(c.branches, y, c.noteW, why, pal.TextDim, bg, 0)
		d.on.Screen.DrawTruncated(c.mac, y, c.macW, "tries again", pal.Blue, bg, 0)
		d.ends(y, domain.AgeSince(rel.At(), d.now), bg)
		return
	}
	text, orange := branches(rel)
	col = pal.TextDim
	if orange {
		col = pal.Orange
	}
	d.on.Screen.DrawTruncated(c.branches, y, c.branchesW, text, col, bg, 0)
	if n := rel.Tries(); n > 0 {
		col = pal.TextDim
		if n > 1 {
			col = pal.Amber
		}
		d.on.Screen.DrawTruncated(c.tries, y, c.triesW, fmt.Sprint(n), col, bg, 0)
	}
	d.on.Screen.DrawTruncated(c.news, y, c.newsW, newIn(rel), pal.TextDim, bg, 0)
	switch ran, now, known := d.book.RanHere(rel); {
	case !rel.Out() && rel.State() == domain.ReleaseAtWork:
		d.on.Screen.DrawTruncated(c.mac, y, c.macW, "not yet", pal.Muted, bg, 0)
	case known && now:
		d.on.Screen.DrawTruncated(c.mac, y, c.macW, "runs here", pal.Emerald, bg, 0)
	case known:
		d.on.Screen.DrawTruncated(c.mac, y, c.macW, "ran "+shortly(ran), pal.Muted, bg, 0)
	}
	switch r.section() {
	case atWork:
		d.ends(y, domain.AgeSince(rel.At(), d.now), bg)
	case outToday:
		d.ends(y, rel.At().Local().Format("15:04"), bg)
	default:
		d.ends(y, rel.At().Local().Format("2 Jan"), bg)
	}
	if far, ok := r.progress(); ok {
		d.far(far, y+1, bg)
	}
}

// far draws how far a release is, below it.
func (d drawing) far(far releasebook.Progress, y int, bg vt.Color) {
	pal, x := d.on.Palette, d.cols.brought
	d.on.Screen.DrawText(x, y, 2, "└─", pal.Border, bg, 0)
	steps := far.Steps()
	segs := make([]render.Segment, len(steps))
	for i, st := range steps {
		segs[i] = render.Segment{Rune: '━', FG: pal.Emerald, Attr: vt.AttrBold}
		switch st.Status {
		case "pending":
			segs[i] = render.Segment{Rune: '─', FG: pal.Muted}
		case "failed":
			segs[i].FG = pal.Crimson
		case "running", "needs_input":
			segs[i].FG = pal.Amber
		}
	}
	at := x + 3
	barW := min(2*len(segs), d.cols.broughtW-3)
	d.on.Screen.DrawSegmentBar(at, y, barW, 1, barW == 2*len(segs), segs, bg)
	text, col := fmt.Sprintf("%d of %d · %s", far.Done(), len(steps), far.Now()), pal.Amber
	if far.Waits() {
		text, col = text+": waits for you", pal.Orange
	}
	at += barW + 1
	d.on.Screen.DrawTruncated(at, y, d.x+d.w-at, text, col, bg, 0)
}

func (d drawing) wayColor(w releasebook.Where) vt.Color {
	switch w.Way() {
	case releasebook.WaitsForYou:
		return d.on.Palette.Orange
	case releasebook.GoesNext, releasebook.BeingReady:
		return d.on.Palette.Blue
	case releasebook.IsInWork, releasebook.InRepair:
		return d.on.Palette.Amber
	case releasebook.IsOut:
		return d.on.Palette.Cyan
	}
	return d.on.Palette.Muted
}

func (d drawing) branch(h releasebook.Branch, y int, bg, fg vt.Color, attr vt.Attr) {
	c := d.cols
	sign := "◷"
	if h.Where().Way() == releasebook.WaitsForYou {
		sign = "?"
	}
	d.sign(y, sign, d.wayColor(h.Where()), bg)
	d.on.Screen.DrawTruncated(c.brought, y, c.broughtW, h.Title(), fg, bg, attr)
	d.on.Screen.DrawTruncated(c.branches, y, c.noteW, h.Why(), d.on.Palette.TextDim, bg, 0)
	d.on.Screen.DrawTruncated(c.mac, y, c.macW, h.Where().Text(), d.wayColor(h.Where()), bg, 0)
	d.ends(y, domain.AgeSince(h.At(), d.now), bg)
}

// part is a branch below its release.
func (d drawing) part(r row, y int, bg vt.Color) {
	c, pal := d.cols, d.on.Palette
	part, now, last := r.ofPart()
	arm, sign, col := "├─", "✗", pal.Crimson
	if last {
		arm = "└─"
	}
	note := releasebook.Nth(part.Try()) + " try"
	switch part.Outcome() {
	case domain.PartWentOut:
		sign, col = "✓", pal.Emerald
		if note = "went out"; part.Try() > 1 {
			note += " at the " + releasebook.Nth(part.Try()) + " try"
		}
	case domain.PartTaken:
		sign, col, note = "●", pal.Amber, "goes out"
	default:
		if why := part.Reason(); why != "" {
			if rest, ok := strings.CutPrefix(why, "The try "); ok {
				note += " " + rest
			} else {
				note += ": " + why
			}
		}
		if c.macW > 0 {
			d.on.Screen.DrawTruncated(c.mac, y, d.x+d.w-c.mac, now.Text(), d.wayColor(now), bg, 0)
		} else if text := now.Text(); text != "" {
			note = text + " · " + note
		}
	}
	d.on.Screen.DrawText(c.brought, y, 2, arm, pal.Border, bg, 0)
	d.on.Screen.DrawText(c.brought+3, y, 1, sign, col, bg, vt.AttrBold)
	d.on.Screen.DrawTruncated(c.brought+5, y, c.broughtW-5, part.Title(), pal.TextDim, bg, 0)
	d.on.Screen.DrawTruncated(c.branches, y, c.noteW, note, pal.Muted, bg, 0)
}

// branches says how many went out, and is true when others did not.
func branches(rel releasebook.Release) (string, bool) {
	in, left := len(rel.In()), len(rel.LeftOut())
	switch {
	case rel.State() == domain.ReleaseGivenUp:
		return "given up", false
	case rel.State() == domain.ReleaseAtWork && in == 1:
		return "1 goes out", false
	case rel.State() == domain.ReleaseAtWork:
		return fmt.Sprintf("%d go out", in), false
	case left > 0:
		return fmt.Sprintf("%d of %d went out", in, in+left), true
	case rel.ByHand() && in == 0:
		return "by hand", false
	case rel.ByHand():
		return fmt.Sprintf("%d · by hand", in), false
	}
	return fmt.Sprintf("%d went out", in), false
}

func newIn(rel releasebook.Release) string {
	var out []string
	if n := rel.News(); n > 0 {
		out = append(out, fmt.Sprintf("%d news", n))
	}
	if n := rel.Things(); n > 0 {
		out = append(out, plural(n, "thing", "things"))
	}
	return strings.Join(out, " · ")
}

func shortly(d time.Duration) string {
	if d < time.Minute {
		return "under 1m"
	}
	return domain.ShortAge(d)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
