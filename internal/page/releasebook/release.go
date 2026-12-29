package releasebook

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Release is one version with its parts.
type Release struct {
	rec   domain.Record
	parts []Part
	tries int
}

func (r Release) Record() domain.Record { return r.rec }
func (r Release) ID() string            { return r.rec.ID }
func (r Release) RepoID() string        { return r.rec.StringProp("repoId") }
func (r Release) State() string         { return r.rec.StringProp("state") }
func (r Release) Out() bool             { return r.State() == domain.ReleaseOut }
func (r Release) Tries() int            { return max(r.tries, r.rec.IntProp("tries")) }

func (r *Release) setTries(total int, lastChain string, chainOf func(string) string) {
	r.tries = total
	if lastChain == "" {
		return
	}
	for i := range r.parts {
		if r.parts[i].in() && (r.parts[i].runID() == "" || chainOf(r.parts[i].runID()) == lastChain) && r.parts[i].Try() < total {
			r.parts[i].setTry(total)
		}
	}
	slices.SortFunc(r.parts, Part.before)
}

// Reason is why it waits or was given up, in one line.
func (r Release) Reason() string { return FirstLine(r.rec.StringProp("reason")) }

// ByHand is a release that no queue made.
func (r Release) ByHand() bool { return r.rec.StringProp("madeBy") != "queue" }

// Version is its number, or what stands there until it has one.
func (r Release) Version() string {
	return cmp.Or(r.rec.StringProp("version"), r.rec.StringProp("tag"), "next")
}

// At is when it went out, or else when it was begun.
func (r Release) At() time.Time {
	if at := domain.EntryTime(r.rec, "releasedAt"); !at.IsZero() {
		return at
	}
	return r.rec.CreatedAt
}

func (r Release) before(o Release) int {
	open := func(r Release) int {
		if domain.ReleaseOpen(r.rec) {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(open(r), open(o)), r.At().Compare(o.At()), cmp.Compare(r.ID(), o.ID()))
}

// Brought says in one line what it is about: its summary, or the branches in it.
func (r Release) Brought() string {
	if text := FirstLine(r.rec.StringProp("summary")); text != "" {
		return text
	}
	in := r.In()
	if len(in) == 0 {
		in = r.LeftOut()
	}
	switch len(in) {
	case 0:
		return "Nothing is known about it"
	case 1:
		return in[0].Title()
	}
	return fmt.Sprintf("%s, and %d more", in[0].Title(), len(in)-1)
}

func linesOf(text string) []string {
	return slices.DeleteFunc(strings.Split(text, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
}

// News and Things count what changed: lines of news, and new or changed settings, keys, actions,
// pages and nouns.
func (r Release) News() int   { return len(linesOf(r.rec.StringProp("news"))) }
func (r Release) Things() int { return len(linesOf(r.rec.StringProp("brings"))) }

// all are its parts, the oldest try first.
func (r Release) all() []Part { return r.parts }

func (r Release) prop(name string) string { return r.rec.StringProp(name) }

// latest is what became of each branch in the last try that had it.
func (r Release) latest() []Part {
	var out []Part
	for _, p := range r.parts {
		if i := slices.IndexFunc(out, p.same); i >= 0 {
			out[i] = p
		} else {
			out = append(out, p)
		}
	}
	return out
}

// In are the branches that went out with it, or that are in it now.
func (r Release) In() []Part {
	return slices.DeleteFunc(r.latest(), func(p Part) bool { return !p.in() })
}

// LeftOut are the branches that a try had, and that did not go along.
func (r Release) LeftOut() []Part { return slices.DeleteFunc(r.latest(), Part.in) }

// OfTry are the branches of one try.
func (r Release) OfTry(n int) []Part {
	return slices.DeleteFunc(slices.Clone(r.parts), func(p Part) bool { return p.Try() != n })
}

// Finds is every text of it that a search looks through.
func (r Release) Finds() string {
	out := []string{r.Version(), r.Brought(), r.rec.StringProp("news")}
	for _, p := range r.parts {
		out = append(out, p.Title(), p.branch())
	}
	return strings.Join(out, " ")
}

// Part is a branch in one try of a release.
type Part struct {
	rec         domain.Record
	tryOverride int
}

func (p Part) known() bool           { return p.rec.ID != "" }
func (p Part) runID() string         { return p.rec.StringProp("runId") }
func (p Part) releaseID() string     { return p.rec.StringProp("releaseId") }
func (p Part) Record() domain.Record { return p.rec }
func (p Part) Title() string {
	return cmp.Or(FirstLine(p.rec.StringProp("title")), p.branch(), "A branch")
}
func (p *Part) setTry(n int) { p.tryOverride = n }

func (p Part) Try() int {
	if p.tryOverride > 0 {
		return p.tryOverride
	}
	return max(1, p.rec.IntProp("try"))
}
func (p Part) Outcome() string { return p.rec.StringProp("outcome") }
func (p Part) Reason() string  { return FirstLine(p.rec.StringProp("reason")) }
func (p Part) entry() string   { return p.rec.StringProp("entryId") }
func (p Part) branch() string  { return p.rec.StringProp("branch") }
func (p Part) in() bool {
	return p.Outcome() == domain.PartWentOut || p.Outcome() == domain.PartTaken
}

func (p Part) before(o Part) int {
	return cmp.Or(cmp.Compare(p.Try(), o.Try()), p.rec.CreatedAt.Compare(o.rec.CreatedAt), cmp.Compare(p.rec.ID, o.rec.ID))
}

func (p Part) same(o Part) bool {
	if p.branch() != "" || o.branch() != "" {
		return p.branch() == o.branch()
	}
	return p.entry() == o.entry()
}

// FirstLine is a text cut to one line.
func FirstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.Join(strings.Fields(line), " ")
}
