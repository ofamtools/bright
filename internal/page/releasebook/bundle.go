package releasebook

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Bundle is what several runs worked for: a release, or a branch that was handed in and is in none.
// A page that lists runs needs no more words for them than these.
type Bundle struct {
	book  *Book
	rel   Release
	entry domain.Record
	why   string // the branch is not out
}

// Stand is how a bundle stands, apart from its runs.
type Stand string

const (
	Over     Stand = "over"
	Dropped  Stand = "dropped"
	Moves    Stand = "moves"     // it goes on without you
	Rests    Stand = "rests"     // nobody goes on with it
	NeedsYou Stand = "needs you" // it does not go on without you
)

// BundleOf is what a run worked for. A run that made a branch ready belongs to the branch until a release
// has taken it.
func (b *Book) BundleOf(runID string) (Bundle, bool) {
	if rel, ok := b.OfRun(runID); ok {
		return Bundle{book: b, rel: rel}, true
	}
	e, ok := b.Entry(b.MakesReady(runID))
	return Bundle{book: b, entry: e, why: b.branch(e).Why()}, ok
}

// Unfinished are the branches that are not out yet.
func (b *Book) Unfinished() []Bundle {
	var out []Bundle
	for _, h := range b.NotOut() {
		out = append(out, Bundle{book: b, entry: h.Record(), why: h.Why()})
	}
	return out
}

func (x Bundle) Whole() bool { return x.entry.ID == "" }

func (x Bundle) Record() domain.Record {
	if x.Whole() {
		return x.rel.Record()
	}
	return x.entry
}

func (x Bundle) ID() string { return x.Record().Kind + ":" + x.Record().ID }

// Label stands in front of the name. A branch has none.
func (x Bundle) Label() string {
	if x.Whole() {
		return x.rel.Version()
	}
	return ""
}

func (x Bundle) Name() string {
	if x.Whole() {
		return x.rel.Brought()
	}
	return FirstLine(x.entry.Title())
}

func (x Bundle) Kind() string {
	if x.Whole() {
		return "Release"
	}
	return "Branch"
}

// SinglePart gives the one branch of a release while it is being made or after it went out.
func (x Bundle) SinglePart() (domain.Record, bool) {
	if parts := x.rel.In(); len(parts) == 1 {
		return parts[0].Record(), true
	}
	return domain.Record{}, false
}

// Finds is every text of it that a search looks through.
func (x Bundle) Finds() string {
	if x.Whole() {
		return x.rel.Finds()
	}
	return x.Name() + " " + x.entry.StringProp("branch")
}

func (x Bundle) Stand() Stand {
	if x.Whole() {
		switch x.rel.State() {
		case domain.ReleaseOut:
			return Over
		case domain.ReleaseGivenUp:
			return Dropped
		}
		if slices.ContainsFunc(x.rel.latest(), func(p Part) bool { return x.book.Now(p).Moves() }) {
			return Moves
		}
		return Rests
	}
	switch w := x.book.WhereIs(x.entry.ID); {
	case w.Way() == WaitsForYou:
		return NeedsYou
	case w.Way() == IsOut:
		return Over
	case w.Moves():
		return Moves
	}
	return Dropped
}

// Says is how it stands, in a sentence.
func (x Bundle) Says() string {
	if !x.Whole() {
		return upper(x.book.WhereIs(x.entry.ID).Text()) + with(": ", x.why)
	}
	switch x.rel.State() {
	case domain.ReleaseOut:
		out := "Out"
		if n := x.rel.Tries(); n > 1 {
			out += " at the " + Nth(n) + " try"
		}
		if _, now, known := x.book.RanHere(x.rel); known && now {
			out += ", and runs here"
		}
		return out
	case domain.ReleaseGivenUp:
		return "Given up" + with(": ", x.rel.Reason())
	}
	return "Waits for the next try" + with(": ", x.book.WhyWaits(x.rel))
}

// At is when it was over, or zero while it is not.
func (x Bundle) At() time.Time {
	if x.Whole() && x.rel.Out() {
		return x.rel.At()
	}
	return time.Time{}
}

// Since is when it was handed in, or begun.
func (x Bundle) Since() time.Time {
	if x.Whole() {
		return x.rel.Record().CreatedAt
	}
	return domain.EntryTime(x.entry, "handedInAt")
}

// Newest is true when nothing newer of the same repo is out.
func (x Bundle) Newest() bool {
	return !slices.ContainsFunc(x.book.Releases(), func(o Release) bool {
		return o.Out() && o.RepoID() == x.rel.RepoID() && o.At().After(x.rel.At())
	})
}

// Prepares is whether a run made a branch ready for it, and Tries whether it tried to make it.
func (x Bundle) Prepares(runID string) bool { return x.book.MakesReady(runID) != "" }
func (x Bundle) Tries(runID string) bool    { return x.book.Try(runID) > 0 }

// Did is what a run did for its bundle: "2nd try", for whom, and what came of it.
type Did struct {
	name, who, what string
	bad             bool
}

func (d Did) Name() string { return d.name }
func (d Did) Who() string  { return d.who }

// What came of it, or "" when only the run itself can say.
func (d Did) What() string { return d.what }

// Failed is true for a run that did all its steps, and still did not bring it out.
func (d Did) Failed() bool { return d.bad }

// DidOf says what a run did that is over. passed is whether all its steps are done, and name is what the
// run is called by itself.
func (x Bundle) DidOf(runID, name string, over, passed bool) Did {
	n := x.book.Try(runID)
	switch {
	case x.Prepares(runID):
		what := ""
		if e, ok := x.book.Entry(x.book.MakesReady(runID)); ok && passed {
			if what = "reviewed and accepted"; x.Whole() {
				what = FirstLine(e.Title())
			}
		}
		return Did{name: "Make ready", who: "1 branch", what: what}
	case n == 0 && passed:
		return Did{name: name, who: "Mabuchii", what: "done"}
	case n == 0:
		return Did{name: name, who: "Mabuchii"}
	}
	parts := x.rel.OfTry(n)
	what, bad := "", false
	went := slices.DeleteFunc(slices.Clone(parts), func(p Part) bool { return p.Outcome() != domain.PartWentOut })
	switch {
	case !over:
	case x.rel.Out() && len(went) == 1:
		what = went[0].Title()
	case x.rel.Out() && len(went) > 1:
		what = fmt.Sprintf("%s, and %d more", went[0].Title(), len(went)-1)
	default:
		if i := slices.IndexFunc(parts, func(p Part) bool { return p.Reason() != "" }); i >= 0 {
			what = upper(x.book.Why(parts[i]))
		}
		if bad = passed; bad {
			what = cmp.Or(what, "nothing went out")
		}
	}
	return Did{name: Nth(n) + " try", who: plural(len(parts), "branch", "branches"), what: what, bad: bad}
}

// ReadyAll says of the runs that made branches ready how many there were, and what came of all. passed
// is the last word on each run, the oldest first.
func (x Bundle) ReadyAll(runIDs []string, passed []bool) (name, who, what string) {
	accepted := map[string]bool{}
	for i, id := range runIDs { // a later run of the same branch counts
		id = x.book.MakesReady(id)
		if e, ok := x.book.Entry(id); ok {
			id = e.ID
		}
		accepted[id] = passed[i]
	}
	n := 0
	for _, yes := range accepted {
		if yes {
			n++
		}
	}
	what = "all were reviewed and accepted"
	if n < len(accepted) {
		what = fmt.Sprintf("%d of %d were accepted", n, len(accepted))
	}
	return "Make ready", plural(len(accepted), "branch", "branches"), what
}

// Count is how many of these there are: releases, and other rows.
func Count(whole, others int) string {
	switch {
	case whole == 0:
		return plural(others, "run", "runs")
	case others == 0:
		return plural(whole, "release", "releases")
	}
	return plural(whole, "release", "releases") + " · " + plural(others, "other", "others")
}
