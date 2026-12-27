package onerelease

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/releasebook"
	"bright/internal/page/whatsnew"
	"bright/internal/render"
	"bright/internal/vt"
)

// on is what a row is about. The keys of the page ask for it.
type on string

const (
	onStep   on = "step"
	onChange on = "change"
	onBranch on = "branch"
	onSource on = "source"
	onTry    on = "try"
	onThing  on = "thing"
	onMore   on = "more" // it shows the rest of its section
	onText   on = "text"
)

// tone names a colour, so that rows can be made without the palette.
type tone int

const (
	plain tone = iota
	muted
	dim
	link
	good
	busy
	bad
	next
	yours
)

func (t tone) color(pal render.Palette) vt.Color {
	return map[tone]vt.Color{
		plain: pal.Text, muted: pal.Muted, dim: pal.TextDim, link: pal.Cyan, good: pal.Emerald, busy: pal.Amber, bad: pal.Crimson,
		next: pal.Blue, yours: pal.Orange,
	}[t]
}

func toneOf(w releasebook.Where) tone {
	switch w.Way() {
	case releasebook.WaitsForYou:
		return yours
	case releasebook.GoesNext, releasebook.BeingReady:
		return next
	case releasebook.IsInWork, releasebook.InRepair:
		return busy
	case releasebook.IsOut:
		return link
	}
	return muted
}

// look is what stands in the columns of a row. Label is a narrow column in front of the title, and End
// stands at the right edge.
type look struct {
	Sign, Label, Title, Value, Detail, End string
	SignIn, TitleIn, ValueIn, EndIn        tone
}

// row is one line of the page.
type row struct {
	is     on
	in     string // the section
	name   string // tells it from the others there
	looks  look
	rec    domain.Record // what enter opens
	has    bool
	part   releasebook.Part
	thing  whatsnew.Thing
	about  string // the lines at the foot, while it is in focus
	absent string // what enter says when there is no record
}

func (r row) on() on                        { return r.is }
func (r row) section() string               { return r.in }
func (r row) called(name string) bool       { return r.name == name }
func (r row) id() string                    { return r.in + " " + r.name }
func (r row) look() look                    { return r.looks }
func (r row) ofThing() whatsnew.Thing       { return r.thing }
func (r row) says() string                  { return r.about }
func (r row) record() (domain.Record, bool) { return r.rec, r.has }

func (r row) nothing() string {
	if r.absent != "" {
		return r.absent
	}
	return "There is nothing to open here"
}

// entry is the branch of a row as it stands in the queue. A branch that stays out has no part in the release.
func (r row) entry(book *releasebook.Book) (domain.Record, bool) {
	if r.has && r.rec.Kind == "queue_entry" {
		return book.Entry(r.rec.ID)
	}
	return book.EntryOf(r.part)
}

// goesBack is true for a branch that can still be given back to its agent.
func (r row) goesBack(book *releasebook.Book) bool {
	if r.is != onBranch {
		return false
	}
	e, ok := r.entry(book)
	return ok && slices.Contains([]string{domain.EntryReady, domain.EntryTaken, domain.EntryGettingReady, domain.EntryWaitsForYou}, e.StringProp("state"))
}

// opens is the row with the record that enter goes to, or with the words for one that is not there.
func (r row) opens(rec domain.Record, ok bool, absent string) row {
	r.rec, r.has, r.absent = rec, ok, absent
	return r
}

func (r row) saying(about string) row { r.about = about; return r }

// heading is what stands above the rows of a section. Value and End name the columns below it.
type heading struct {
	Title, Count, Note, Value, End string
}

// rows is what the page lists.
type rows struct {
	all   []row
	heads map[string]heading
	far   releasebook.Progress // of a release at work
	isFar bool
	note  string // below the rows
}

func (l rows) size() int                              { return len(l.all) }
func (l rows) begins(i int) bool                      { return i == 0 || l.all[i].section() != l.all[i-1].section() }
func (l rows) heading(section string) heading         { return l.heads[section] }
func (l rows) below() string                          { return l.note }
func (l rows) progress() (releasebook.Progress, bool) { return l.far, l.isFar }

// brings is true when things of the program came with it.
func (l rows) brings() bool {
	return slices.ContainsFunc(l.all, func(r row) bool { return r.on() == onThing })
}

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
	switch {
	case !l.begins(i):
		return 1
	case first:
		return 2
	}
	return 3
}

// head is how many lines stand above the rows.
func (l rows) head() int {
	if l.isFar {
		return headLines + 2
	}
	return headLines
}

// foldedTo is how many rows of a long section show before it is opened.
const foldedTo = 4

// add puts a section below the others, folded when it is long and may fold.
func (l *rows) add(head heading, folds, opened bool, of ...row) {
	if len(of) == 0 {
		return
	}
	l.heads[of[0].section()] = head
	if !folds || len(of) <= foldedTo+2 {
		l.all = append(l.all, of...)
		return
	}
	words := "▴ show less"
	if !opened {
		words = "▸ " + number(len(of)-foldedTo) + " more"
		of = of[:foldedTo]
	}
	l.all = append(append(l.all, of...), row{is: onMore, in: of[0].section(), name: "more", looks: look{Title: words, TitleIn: muted}})
}

func readRows(s page.Snapshot, book *releasebook.Book, rel releasebook.Release, open map[string]bool) rows {
	r := reading{s: s, book: book, rel: rel, search: domain.CompileFilterMode(s.FilterMode("*"), s.Search())}
	l := rows{heads: map[string]heading{}}
	add := func(head heading, folds bool, all []row) {
		all = slices.DeleteFunc(all, r.hides)
		l.add(head, folds && !r.searching(), open[head.Title], all...)
	}
	in, left := rel.In(), rel.LeftOut()
	if rel.State() == domain.ReleaseAtWork {
		if l.far, l.isFar = book.ProgressOf(s, rel); l.isFar {
			add(r.steps(l.far))
		}
		add(r.goes("GOES OUT", in))
		add(r.leftOut(left))
		add(r.staysOut())
		add(r.tries())
		add(r.sources())
		add(r.changes("WHAT IT BRINGS"))
	} else if len(left) > 0 {
		add(r.goes("WENT OUT", in))
		add(r.leftOut(left))
		add(r.tries())
		add(r.changes("WHAT CHANGED"))
		add(r.sources())
	} else {
		add(r.changes("WHAT CHANGED"))
		add(r.goes("BRANCHES", in))
		add(r.sources())
		add(r.tries())
	}
	things, note := r.things()
	for _, section := range things {
		add(section.head, true, section.rows)
	}
	if l.note = note; r.searching() {
		l.note = ""
	}
	return l
}
