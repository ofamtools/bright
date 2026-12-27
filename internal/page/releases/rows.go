package releases

import (
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/releasebook"
)

const (
	atWork   = "AT WORK"
	notOut   = "NOT OUT YET"
	outToday = "OUT TODAY"
	earlier  = "EARLIER"
)

var sections = []string{atWork, notOut, outToday, earlier}

// row is a release, a branch of one, a branch that is not out, or the one that opens the earlier ones.
type row struct {
	in     string
	rel    *releasebook.Release
	part   *releasebook.Part
	branch *releasebook.Branch
	where  releasebook.Where    // the part, now
	last   bool                 // of the parts
	far    releasebook.Progress // of a release at work
	isFar  bool
}

func (r row) release() (releasebook.Release, bool) {
	if r.rel == nil {
		return releasebook.Release{}, false
	}
	return *r.rel, true
}

func (r row) ofPart() (p releasebook.Part, now releasebook.Where, last bool) {
	return *r.part, r.where, r.last
}

func (r row) ofBranch() (releasebook.Branch, bool) {
	if r.branch == nil {
		return releasebook.Branch{}, false
	}
	return *r.branch, true
}

// progress is only there while the release is at work.
func (r row) progress() (releasebook.Progress, bool) { return r.far, r.isFar }

// withProgress is the row of a release at work.
func (r row) withProgress(s page.Snapshot, book *releasebook.Book) row {
	r.far, r.isFar = book.ProgressOf(s, *r.rel)
	return r
}

// parts are the rows below a release: what did not go along, and all of it while it is open.
func (r row) parts(book *releasebook.Book, open bool) []row {
	if r.rel == nil {
		return nil
	}
	var parts []releasebook.Part
	if r.in != notOut { // what waits with it has a row of its own there
		parts = r.rel.LeftOut()
	}
	if open {
		parts = append(r.rel.In(), r.rel.LeftOut()...)
	}
	out := make([]row, len(parts))
	for i := range parts {
		out[i] = row{in: r.in, rel: r.rel, part: &parts[i], where: book.Now(parts[i]), last: i == len(parts)-1}
	}
	return out
}

func (r row) section() string   { return r.in }
func (r row) inside() bool      { return r.part != nil }
func (r row) releaseID() string { return r.rel.ID() }

func (r row) record() (domain.Record, bool) {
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

func (r row) id() string {
	if rec, ok := r.record(); ok {
		return rec.ID
	}
	return r.in
}

func (r row) lines() int {
	if r.isFar {
		return 2
	}
	return 1
}

// rows is what the page lists, with how many there are of each.
type rows struct {
	all    []row
	counts map[string]int
	since  time.Time // the oldest release
}

func (l rows) size() int           { return len(l.all) }
func (l rows) count(in string) int { return l.counts[in] }
func (l rows) oldest() time.Time   { return l.since }
func (l rows) begins(i int) bool   { return i == 0 || l.all[i].section() != l.all[i-1].section() }
func (l rows) index(id string) int {
	return slices.IndexFunc(l.all, func(r row) bool { return r.id() == id })
}
func (l rows) at(i int) (row, bool) {
	if i < 0 || i >= len(l.all) {
		return row{}, false
	}
	return l.all[i], true
}

// height is the lines of a row with the heading above it.
func (l rows) height(i int, first bool) int {
	h := l.all[i].lines()
	if l.begins(i) {
		if !first {
			h++
		}
		if l.all[i].section() != earlier {
			h++
		}
	}
	return h
}

func (l *rows) add(r ...row) { l.all = append(l.all, r...) }

func readRows(s page.Snapshot, book *releasebook.Book, repo string, open map[string]bool) rows {
	l := rows{counts: map[string]int{}}
	search := domain.CompileFilterMode(s.FilterMode("*"), s.Search())
	hit := func(name, more string) bool {
		_, ok := search.MatchFields(name, "", more)
		return search.IsEmpty() || ok
	}
	in := map[string][]row{}
	for _, h := range book.NotOut() {
		if book.RepoOf(h.Record()) == repo && hit(h.Title(), h.Title()+" "+h.Record().StringProp("branch")) {
			in[notOut] = append(in[notOut], row{in: notOut, branch: &h})
		}
	}
	for _, rel := range book.Releases() {
		if rel.RepoID() != repo || !hit(rel.Brought(), rel.Finds()) {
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
		if where == earlier && len(in[where]) > 0 {
			if l.add(row{in: earlier}); !open[earlier] && search.IsEmpty() {
				continue
			}
		}
		for _, r := range in[where] {
			if where == atWork {
				r = r.withProgress(s, book)
			}
			l.add(append([]row{r}, r.parts(book, open[r.id()])...)...)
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
