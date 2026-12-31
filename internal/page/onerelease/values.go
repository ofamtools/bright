package onerelease

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/releasebook"
	pagevalue "ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

var (
	text  = declarative.Text
	toned = declarative.Toned
	flag  = declarative.Flag
)

// forThings are the edges of the view for the things that What's new draws. Its values begin one cell before
// their text, since a choice has a colored cell there.
func forThings(x, w int) whatsnew.Columns {
	title, right := x+6, x+w-2
	inner := right - title
	valueW, detailW, detail := inner*40/100, 0, 0
	titleW := inner - valueW - 2
	if inner >= 104 {
		valueW, detailW = inner*28/100, inner*24/100
		detail, titleW = right-detailW, inner-detailW-2-valueW-2
	}
	return whatsnew.Columns{
		Mark: title - 2, Title: title, TitleW: titleW - 1, Sign: title + titleW, Value: title + titleW + 1, ValueW: valueW + 1,
		Detail: detail, DetailW: detailW, W: inner,
	}
}

func drawnAt(at declarative.Place) whatsnew.Columns {
	return forThings(at.Canvas.Area.X, at.Canvas.Area.W)
}

func (p *Page) drawThing(at declarative.Place) {
	p.shelf.Draw(at.Canvas, at.Snapshot, drawnAt(at), p.rows[at.Line].thing, at.Rect.Y, at.Back, at.Focused)
}

func (p *Page) drawChange(at declarative.Place) {
	whatsnew.DrawChange(at.Canvas, at.Snapshot, drawnAt(at), p.rows[at.Line].rec, at.Rect.Y, at.Back)
}

func (p *Page) drawAbout(at declarative.Place) {
	about, _ := p.foot(at.Snapshot)
	whatsnew.DrawAbout(at.Canvas, at.Snapshot, at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.H, about)
}

// drawProgress draws the steps of the release at work, from the left edge of the page on.
func (p *Page) drawProgress(at declarative.Place) {
	segs, w := p.far.Segments(at.Canvas.Palette), at.Rect.W+4
	unit, gap := render.SegmentUnit(len(segs), w)
	at.Canvas.Screen.DrawSegmentBar(at.Rect.X-4, at.Rect.Y, w, unit, gap, segs, at.Back)
}

// values are those of the page as a whole.
func (p *Page) values(rel releasebook.Release, s page.Snapshot) []value.Field {
	_, keys := p.foot(s)
	out := []value.Field{
		text("version", rel.Version()), stands(rel, s.Now()), flag("out", rel.Out()), text("brought", rel.Brought()),
		text("facts", p.facts(rel, s.Now())), text("keys", keys), text("below", p.note),
		flag("searching", s.Search() != ""), text("nothing", "Nothing in it has “"+s.Search()+"” in its name"),
	}
	if o, ok := p.book.Beside(rel, -1); ok {
		out = append(out, text("newer", "K "+o.Version()), text("newerID", o.ID()))
	}
	if o, ok := p.book.Beside(rel, 1); ok {
		out = append(out, text("older", "J "+o.Version()), text("olderID", o.ID()))
	}
	if far := p.far; p.isFar {
		words, tone := fmt.Sprintf("%d of %d · %s", far.Done(), len(far.Steps()), far.Now()), "amber"
		if far.Waits() {
			words, tone = words+": waits for you", "orange"
		}
		out = append(out, toned("far", words, tone))
	}
	return out
}

func (p *Page) facts(rel releasebook.Release, now time.Time) string {
	facts := []string{p.book.Repo(rel.RepoID())}
	if v := p.book.Since(rel); v != "" {
		facts = append(facts, "since "+v)
	}
	facts = append(facts, p.book.Here(rel, now))
	if !rel.Out() && rel.State() != domain.ReleaseAtWork {
		facts = append(facts, p.book.WhyWaits(rel))
	}
	if brings(p.rows) {
		facts = append(facts, "+ new  ~ changed  − gone  ≠ not default  "+pagevalue.DefaultSign+" default")
	}
	return strings.Join(slices.DeleteFunc(facts, func(text string) bool { return text == "" }), " · ")
}

// stands is the state of a release in words.
func stands(rel releasebook.Release, now time.Time) value.Field {
	switch rel.State() {
	case domain.ReleaseOut:
		return toned("state", "out "+releasebook.Day(rel.At(), now), "emerald")
	case domain.ReleaseAtWork:
		return toned("state", "at work · "+releasebook.Nth(max(1, rel.Tries()))+" try", "amber")
	case domain.ReleaseWaits:
		return toned("state", "not out · waits for the next try", "orange")
	case domain.ReleaseGivenUp:
		return toned("state", "given up", "muted")
	}
	return toned("state", "planned", "blue")
}

// foot is what the row in focus is about, and the keys that work on it.
func (p *Page) foot(s page.Snapshot) (about, keys string) {
	rk := func(cmd, fb string) string { return page.CommandKey(s, "release", cmd, 0, fb) }
	r, _ := p.current()
	about = r.about
	switch r.is {
	case onThing:
		about, keys = p.shelf.About(s, r.thing, p.cols())
	case onChange:
		_, keys = whatsnew.AboutChange(s, r.rec)
	case onMore:
		keys = page.Hint("show or fold them", rk("open", "enter"))
	case onStep:
		keys = page.JoinHints(page.Hint("open the run", rk("open", "enter")), page.Hint("its agent", rk("agent", "v")))
	case onBranch:
		keys = page.Hint("open the branch", rk("open", "enter"))
		if goesBack(r, p.book) {
			keys = page.JoinHints(keys, page.Hint("give it back", rk("give_back", "b")))
		}
	case onTry, onSource:
		keys = page.Hint("open", rk("open", "enter"))
	}
	return about, page.JoinHints(
		keys,
		page.HintWith(" ", "sections", page.MotionKey(s, "root", -1, "{"), page.MotionKey(s, "root", 1, "}")),
		page.HintWith(" ", "older and newer", rk("older", "J"), rk("newer", "K")),
		page.Hint("all releases", rk("esc", "esc")),
	)
}

func (p *Page) line(r row, s page.Snapshot) declarative.Line {
	out := declarative.Line{Key: idOf(r), Section: r.in, Heading: true}
	if r.has {
		out.Record = r.rec
	}
	head := p.heads[r.in]
	out.Values = func() []value.Field {
		marked := r.has && r.is != onStep
		return append(r.looks.values(p.width >= 112),
			text("count", head.Count), text("note", head.Note), text("names", head.Value), text("namesEnd", head.End), text("on", string(r.is)),
			flag("plain", r.is != onThing && r.is != onChange), flag("marked", marked), flag("starred", marked && s.Starred(r.rec)))
	}
	return out
}

// values puts the value and the detail together when the page has one column for both.
func (at look) values(wide bool) []value.Field {
	joined, in := at.Value, cmp.Or(at.ValueIn, "text")
	split := wide && at.Value != "" && at.Detail != ""
	if at.Value == "" {
		joined, in = at.Detail, "muted"
	} else if at.Detail != "" {
		joined += " · " + at.Detail
	}
	return []value.Field{
		toned("sign", at.Sign, cmp.Or(at.SignIn, "text")), text("label", at.Label), toned("title", at.Title, cmp.Or(at.TitleIn, "text")),
		toned("value", at.Value, in), text("detail", at.Detail), toned("joined", joined, in), flag("split", split),
		toned("end", at.End, cmp.Or(at.EndIn, "text")), flag("alone", at.Value == "" && at.Detail == "" && at.End == ""),
	}
}
