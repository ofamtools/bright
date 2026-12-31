package onerelease

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/page/whatsnew"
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

// look is what stands in the columns of a row. Label is a narrow column in front of the title, and End
// stands at the right edge.
type look struct {
	Sign, Label, Title, Value, Detail, End string
	SignIn, TitleIn, ValueIn, EndIn        string // names of colors, and "" for that of a text
}

// row is one line of the page. It is plain data.
type row struct {
	is     on
	in     string // the section
	name   string // tells it from the others there
	looks  look
	rec    domain.Record // what enter opens
	has    bool
	step   page.StepResult
	part   releasebook.Part
	thing  whatsnew.Thing
	about  string // the lines at the foot, while it is in focus
	absent string // what enter says when there is no record
}

func idOf(r row) string { return r.in + " " + r.name }

func nothing(r row) string {
	if r.absent != "" {
		return r.absent
	}
	return "There is nothing to open here"
}

// entry is the branch of a row as it stands in the queue. A branch that stays out has no part in the release.
func entryOf(r row, book *releasebook.Book) (domain.Record, bool) {
	if r.has && r.rec.Kind == "queue_entry" {
		return book.Entry(r.rec.ID)
	}
	return book.EntryOf(r.part)
}

// goesBack is true for a branch that can still be given back to its agent.
func goesBack(r row, book *releasebook.Book) bool {
	if r.is != onBranch {
		return false
	}
	e, ok := entryOf(r, book)
	return ok && slices.Contains([]string{domain.EntryReady, domain.EntryTaken, domain.EntryGettingReady, domain.EntryWaitsForYou}, e.StringProp("state"))
}

// opens is the row with the record that enter goes to, or with the words for one that is not there.
func opens(r row, rec domain.Record, ok bool, absent string) row {
	r.rec, r.has, r.absent = rec, ok, absent
	return r
}

func saying(r row, about string) row { r.about = about; return r }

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

// brings is true when things of the program came with it.
func brings(all []row) bool {
	return slices.ContainsFunc(all, func(r row) bool { return r.is == onThing })
}

// foldedTo is how many rows of a long section show before it is opened.
const foldedTo = 4

// add puts a section below the others, folded when it is long and may fold.
func addTo(l *rows, head heading, folds, opened bool, of ...row) {
	if len(of) == 0 {
		return
	}
	l.heads[of[0].in] = head
	if !folds || len(of) <= foldedTo+2 {
		l.all = append(l.all, of...)
		return
	}
	words := "▴ show less"
	if !opened {
		words = "▸ " + number(len(of)-foldedTo) + " more"
		of = of[:foldedTo]
	}
	l.all = append(append(l.all, of...), row{is: onMore, in: of[0].in, name: "more", looks: look{Title: words, TitleIn: "muted"}})
}

func readRows(s page.Snapshot, book *releasebook.Book, rel releasebook.Release, open func(section string) bool) rows {
	r := reading{s: s, book: book, rel: rel, search: domain.CompileFilterMode(s.FilterMode("*"), s.Search())}
	l := rows{heads: map[string]heading{}}
	add := func(head heading, folds bool, all []row) {
		all = slices.DeleteFunc(all, r.hides)
		addTo(&l, head, folds && !r.searching(), open(head.Title), all...)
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
