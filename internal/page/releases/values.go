package releases

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/here"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

var (
	text  = declarative.Text
	toned = declarative.Toned
	flag  = declarative.Flag
)

// values are those of the page as a whole.
func (p *Page) values(l rows, s page.Snapshot) []value.Field {
	head := []declarative.Word{{Text: "None is at work", Tone: "dim"}}
	add := func(text, tone string, bold bool) {
		head = append(head, declarative.Word{Text: " · ", Tone: "muted", Cut: true}, declarative.Word{Text: text, Tone: tone, Bold: bold})
	}
	if n := l.counts[atWork]; n > 0 {
		head[0] = declarative.Word{Text: fmt.Sprintf("%d at work", n), Tone: "amber", Bold: true}
	}
	if l.branches > 0 {
		add(plural(l.branches, "branch is", "branches are")+" not out yet", "orange", true)
	}
	add(fmt.Sprintf("%d out today", l.counts[outToday]), "dim", false)
	name, nothing, hint := "", "There is no release yet. A queue that releases a repo writes them down.", "/ find · f repo"
	if p.repo != "" {
		name = p.repoName(p.repo)
	}
	if s.Search() != "" {
		nothing = "No release has “" + s.Search() + "” in it."
	}
	if len(l.all) > 0 {
		hint = p.hint()
	}
	return []value.Field{
		declarative.Words("head", head...), text("repo", name), text("nothing", nothing), text("hint", hint), flag("searching", s.Search() != ""),
	}
}

func (p *Page) hint() string {
	r := p.current()
	out := "enter open the release · space what is in it"
	switch {
	case inside(r):
		out = "enter open the branch · h back to the release"
	case r.branch != nil:
		out = "enter open the branch"
	case r.rel == nil:
		out = "enter show or fold them"
	case p.host.Open(idOf(r)):
		out = "enter open the release · space close"
	}
	if out += " · / find"; len(p.book.Repos()) > 1 {
		out += " · f other repos"
	}
	return out
}

func (p *Page) lines(l rows, s page.Snapshot) []declarative.Line {
	out := make([]declarative.Line, len(l.all))
	for i, r := range l.all {
		out[i] = lineOf(r, func() []value.Field {
			rec, marked := recordOf(r)
			count := fmt.Sprint(l.counts[r.in])
			switch r.in {
			case notOut:
				count += "  handed in, and in no version"
			case earlier:
				count = plural(l.counts[earlier], "release", "releases") + ", since " + l.since.Local().Format("2 January")
			}
			fields := []value.Field{text("count", count), flag("marked", marked), flag("starred", rec.BoolProp("starred")), flag("earlier", !marked)}
			switch {
			case r.part != nil:
				return append(fields, p.partValues(r)...)
			case r.branch != nil:
				return append(fields, branchValues(*r.branch, s.Now())...)
			case r.rel != nil:
				return append(fields, p.releaseValues(r, l.here.win, s.Now())...)
			}
			return fields
		})
	}
	p.mark(out, l.here)
	return out
}

// ends is the time at the end of a row.
func ends(at string) value.Field { return text("out", fmt.Sprintf("%6s", at)) }

func note(text string) []value.Field {
	return []value.Field{{Name: "note", Value: value.TextOf(text)}, {Name: "noteNarrow", Value: value.TextOf(text)}}
}

var signs = map[string]value.Field{
	domain.ReleaseAtWork: toned("sign", "●", "amber"), domain.ReleaseGivenUp: toned("sign", "–", "zinc"),
	domain.ReleasePlanned: toned("sign", "◷", "blue"), domain.ReleaseWaits: toned("sign", "◷", "blue"),
}

func (p *Page) releaseValues(r row, win here.Window, now time.Time) []value.Field {
	rel := *r.rel
	sign, ok := signs[rel.State()]
	if !ok {
		sign = toned("sign", "✓", "emerald")
	}
	out := []value.Field{sign, text("version", rel.Version()), text("title", rel.Brought())}
	if r.in == notOut {
		why := "it is planned"
		if rel.State() == domain.ReleaseWaits {
			why = "tried " + plural(max(1, rel.Tries()), "time", "times")
			if reason := p.book.WhyWaits(rel); reason != "" {
				why += ": " + reason
			}
		}
		return append(append(out, note(why)...), toned("mac", "tries again", "blue"), ends(domain.AgeSince(rel.At(), now)))
	}
	at, tries := rel.At().Local().Format("2 Jan"), toned("tries", "", "dim")
	switch r.in {
	case atWork:
		at = domain.AgeSince(rel.At(), now)
	case outToday:
		at = rel.At().Local().Format("15:04")
	}
	if n := rel.Tries(); n > 1 {
		tries = toned("tries", fmt.Sprint(n), "amber")
	} else if n > 0 {
		tries = toned("tries", fmt.Sprint(n), "dim")
	}
	return append(out, branches(rel), tries, text("news", newIn(rel)), p.onThisMac(rel, win), ends(at), flag("far", r.isFar))
}

// onThisMac speaks of the daemon. A window that runs something else than it says whose it is.
func (p *Page) onThisMac(rel releasebook.Release, win here.Window) value.Field {
	switch ran, now, known := p.book.RanHere(rel); {
	case rel.State() == domain.ReleaseAtWork:
		return toned("mac", "not yet", "muted")
	case known && now && win.Known() && !win.Runs(rel.Version()):
		return toned("mac", "daemon runs", "emerald")
	case known && now:
		return toned("mac", "runs here", "emerald")
	case known && ran < time.Minute:
		return toned("mac", "ran under 1m", "muted")
	case known:
		return toned("mac", "ran "+domain.ShortAge(ran), "muted")
	}
	return text("mac", "")
}

// slantedReleaseSegments maps classic release step segments onto Dashboard's
// slanted parallelogram runes while preserving each step's color and emphasis.
func slantedReleaseSegments(segs []render.Segment) []render.Segment {
	out := make([]render.Segment, len(segs))
	for i, seg := range segs {
		if seg.Rune == '─' {
			seg.Rune = '▱'
		} else {
			seg.Rune = '▰'
		}
		out[i] = seg
	}
	return out
}

// drawFar draws how far a release is, below it.
func (p *Page) drawFar(at declarative.Place) {
	pal, scr, far := at.Canvas.Palette, at.Canvas.Screen, p.rows[at.Line].far
	segs := far.Segments(pal)
	if at.Snapshot.Flag(domain.SlantedProgressBarsSetting, true) {
		segs = slantedReleaseSegments(segs)
	}
	x, y, w := at.Rect.X+3, at.Rect.Y, min(2*len(segs), at.Rect.W-3)
	scr.DrawSegmentBar(x, y, w, 1, w == 2*len(segs), segs, at.Back)
	words, col := fmt.Sprintf("%d of %d · %s", far.Done(), len(segs), far.Now()), pal.Amber
	if far.Waits() {
		words, col = words+": waits for you", pal.Orange
	}
	x += w + 1
	scr.DrawTruncated(x, y, at.Canvas.Area.X+at.Canvas.Area.W-2-x, words, col, at.Back, 0)
}

func branchValues(h releasebook.Branch, now time.Time) []value.Field {
	sign, tone := "◷", h.Where().Tone()
	if h.Where().Way() == releasebook.WaitsForYou {
		sign = "?"
	}
	return append(note(h.Why()), toned("sign", sign, tone), text("title", h.Title()), toned("mac", h.Where().Text(), tone), ends(domain.AgeSince(h.At(), now)))
}

// partValues are those of a branch below its release.
func (p *Page) partValues(r row) []value.Field {
	arm, part := "├─", *r.part
	if r.last {
		arm = "└─"
	}
	out := []value.Field{flag("part", true), text("arm", arm), text("title", part.Title())}
	nth := releasebook.Nth(part.Try()) + " try"
	switch part.Outcome() {
	case domain.PartWentOut:
		said := "went out"
		if part.Try() > 1 {
			said += " at the " + nth
		}
		return append(append(out, note(said)...), toned("mark", "✓", "emerald"))
	case domain.PartTaken:
		return append(append(out, note("goes out")...), toned("mark", "●", "amber"))
	}
	if why := p.book.Why(part); strings.HasPrefix(why, "failed at ") {
		nth += " " + why
	} else if why != "" {
		nth += ": " + why
	}
	now, narrow := p.book.Now(part), nth
	if now.Text() != "" { // a narrow page has no column for it
		narrow = now.Text() + " · " + nth
	}
	return append(out, toned("mark", "✗", "crimson"), text("note", nth), text("noteNarrow", narrow), toned("mac", now.Text(), now.Tone()))
}

// branches says how many went out, in another color when others did not.
func branches(rel releasebook.Release) value.Field {
	in, left := len(rel.In()), len(rel.LeftOut())
	words, tone := fmt.Sprintf("%d went out", in), "dim"
	switch {
	case rel.State() == domain.ReleaseGivenUp:
		words = "given up"
	case rel.State() == domain.ReleaseAtWork && in == 1:
		words = "1 goes out"
	case rel.State() == domain.ReleaseAtWork:
		words = fmt.Sprintf("%d go out", in)
	case left > 0:
		words, tone = fmt.Sprintf("%d of %d went out", in, in+left), "orange"
	case rel.ByHand() && in == 0:
		words = "by hand"
	case rel.ByHand():
		words = fmt.Sprintf("%d · by hand", in)
	}
	return toned("branches", words, tone)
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

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
