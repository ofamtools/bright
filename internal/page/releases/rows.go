package releases

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/o-tui/value"
)

const (
	atWork   = "AT WORK"
	notOut   = "NOT OUT YET"
	outToday = "OUT TODAY"
	earlier  = "EARLIER"
)

var sections = []string{atWork, notOut, outToday, earlier}

// row is plain data: a release, a branch of one, a branch that is not out, or the one that opens the earlier ones.
type row struct {
	in     string
	under  int // the row that it belongs to, counted from 1
	rel    *releasebook.Release
	part   *releasebook.Part
	branch *releasebook.Branch
	pinned bool                 // it shows although that row is closed
	last   bool                 // of the parts
	far    releasebook.Progress // of a release at work
	isFar  bool
}

func inside(r row) bool      { return r.part != nil }
func releaseID(r row) string { return r.rel.ID() }

func recordOf(r row) (domain.Record, bool) {
	switch {
	case r.part != nil:
		return r.part.Record(), true
	case r.rel != nil:
		return r.rel.Record(), true
	case r.branch != nil:
		return r.branch.Record(), true
	}
	return domain.Record{}, false
}

func idOf(r row) string {
	if rec, ok := recordOf(r); ok {
		return rec.ID
	}
	return r.in
}

func lineOf(r row, values func() []value.Field) declarative.Line {
	rec, _ := recordOf(r)
	out := declarative.Line{Key: idOf(r), Section: r.in, Heading: r.in != earlier, Under: r.under, Pinned: r.pinned, Record: rec, Values: values}
	if r.isFar {
		out.Height = 2
	}
	return out
}

// rows is what the page lists, with how many there are of each.
type rows struct {
	all      []row
	counts   map[string]int
	branches int       // not out
	since    time.Time // the oldest release
	search   bool
	here     divider
}

// addRelease puts a release and its branches in the list. What did not go along shows while it is closed.
func addRelease(l *rows, r row) {
	l.all = append(l.all, r)
	under, in := len(l.all), r.rel.In()
	all := append(in, r.rel.LeftOut()...)
	for i, part := range all {
		isLeft := i >= len(in)
		l.all = append(l.all, row{
			in: r.in, under: under, rel: r.rel, part: &part, last: i == len(all)-1,
			pinned: isLeft && r.in != notOut, // what waits with it has a row of its own there
		})
	}
}

func (p *Page) sort(s page.Snapshot) rows {
	search := domain.CompileFilterMode(s.FilterMode("*"), s.Search())
	l := rows{counts: map[string]int{}, search: !search.IsEmpty()}
	hit := func(name, more string) bool {
		_, ok := search.MatchFields(name, "", more)
		return !l.search || ok
	}
	in := map[string][]row{}
	for _, h := range p.book.NotOut() {
		if p.book.RepoOf(h.Record()) == p.repo && hit(h.Title(), h.Title()+" "+h.Record().StringProp("branch")) {
			in[notOut] = append(in[notOut], row{in: notOut, branch: &h})
			l.branches++
		}
	}
	for _, rel := range p.book.Releases() {
		if rel.RepoID() != p.repo || !hit(rel.Brought(), rel.Finds()) {
			continue
		}
		where := sectionOf(rel, s.Now())
		in[where] = append(in[where], row{in: where, rel: &rel})
		if l.since.IsZero() || rel.At().Before(l.since) {
			l.since = rel.At()
		}
	}
	for _, where := range sections {
		l.counts[where] = len(in[where])
		under := 0
		if where == earlier && len(in[where]) > 0 {
			l.all = append(l.all, row{in: earlier})
			under = len(l.all)
		}
		for _, r := range in[where] {
			r.under, r.pinned = under, l.search
			if where == atWork {
				r.far, r.isFar = p.book.ProgressOf(s, *r.rel)
			}
			if r.rel != nil {
				addRelease(&l, r)
			} else {
				l.all = append(l.all, r)
			}
		}
	}
	return l
}

func sectionOf(rel releasebook.Release, now time.Time) string {
	switch rel.State() {
	case domain.ReleaseAtWork:
		return atWork
	case domain.ReleaseOut, domain.ReleaseGivenUp:
		if rel.At().Local().Format(time.DateOnly) == now.Local().Format(time.DateOnly) {
			return outToday
		}
		return earlier
	}
	return notOut
}
