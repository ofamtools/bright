package releasebook

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// farBehind puts the ways of what is not out in order: what is farthest from it is why the whole is not.
var farBehind = []Way{WaitsForYou, InRepair, BeingReady, GoesNext, IsInWork, GivenUp}

// worksOf is what was handed in for a record: first what is not out, the farthest behind before the
// others, then what is out, the newest first. What was given up counts only when there is nothing else.
func (p *Places) worksOf(ref domain.Ref) (open, out []*work) {
	var dropped []*work
	for _, w := range p.of[ref] {
		switch {
		case w.isOut():
			out = append(out, w)
		case w.counts():
			open = append(open, w)
		case w.at().Way() == GivenUp:
			dropped = append(dropped, w)
		}
	}
	if len(open)+len(out) == 0 {
		return dropped, nil
	}
	slices.SortStableFunc(open, func(x, y *work) int {
		return cmp.Compare(slices.Index(farBehind, x.at().Way()), slices.Index(farBehind, y.at().Way()))
	})
	return open, out
}

// Short says it for a row in a list: "out in v1.2.3 +2", or how the work goes on. It is empty when nothing
// was handed in.
func (p *Places) Short(ref domain.Ref) string {
	open, out := p.worksOf(ref)
	switch {
	case len(open) > 0:
		return open[0].at().Text()
	case len(out) == 0:
		return ""
	}
	text := outIn(out[0])
	if n := len(releasesOf(out)); n > 1 {
		text += fmt.Sprintf(" +%d", n-1)
	}
	return text
}

func outIn(w *work) string {
	if w.at().Release().ID() == "" {
		return w.at().Text()
	}
	return "out " + w.at().Text()
}

// releasesOf are the different releases of what is out, the newest first.
func releasesOf(out []*work) []Release {
	var all []Release
	for _, w := range out {
		if r := w.at().Release(); r.ID() != "" && !slices.ContainsFunc(all, func(o Release) bool { return o.ID() == r.ID() }) {
			all = append(all, r)
		}
	}
	return all
}

// OutIn says in which release the work for a record went out, or why it is not out yet. The steps of runs
// are read from s, as they are now.
func (p *Places) OutIn(s Source, ref domain.Ref, now time.Time) page.OutIn {
	open, out := p.worksOf(ref)
	if len(open)+len(out) == 0 {
		return page.OutIn{}
	}
	about := page.OutInPart{Title: "RELEASE"}
	if len(open) == 0 {
		about.Rows = p.isOut(out, now)
	} else {
		about.Rows = p.notOut(s, open, out, now)
	}
	parts := []page.OutInPart{about}
	if rows := p.tried(open, now); len(rows) > 0 {
		parts = append(parts, page.OutInPart{Title: fmt.Sprintf("TRIED BEFORE (%d)", len(rows)), Rows: rows})
	}
	if n := len(open) + len(out); n > 1 {
		rows := make([]page.OutInRow, 0, n)
		for _, w := range append(slices.Clone(open), out...) {
			rows = append(rows, p.branchRow(w, now))
		}
		parts = append(parts, page.OutInPart{Title: fmt.Sprintf("BRANCHES (%d)", n), Rows: rows})
	}
	return page.OutIn{Short: p.Short(ref), Out: len(open) == 0, Parts: parts}
}

func (p *Places) isOut(out []*work, now time.Time) []page.OutInRow {
	first, all := out[0], releasesOf(out)
	rel := first.at().Release()
	if rel.ID() == "" {
		return []page.OutInRow{{Main: true, Sign: "✓", Tone: "emerald", Name: "On main", Says: "in which version is not written down", Open: first.opens()}}
	}
	open := rel.Record().Ref()
	rows := []page.OutInRow{{
		Main: true, Sign: "✓", Tone: "emerald", Name: "Out in " + rel.Version(), Says: rel.Brought(), When: Day(rel.At(), now), Open: open,
	}}
	if n := first.last().Try(); n > 1 {
		rows = append(rows, page.OutInRow{Name: "With", Says: "the " + Nth(n) + " try", Open: open})
	}
	if text := p.book.Here(rel, now); text != "" {
		rows = append(rows, page.OutInRow{Name: "This machine", Says: text, Open: open})
	}
	if len(all) > 1 {
		rows = append(rows, page.OutInRow{Name: "Before that", Says: versions(all[1:]), Open: all[1].Record().Ref()})
	}
	return rows
}

// versions names a few of them, and how many more there are.
func versions(all []Release) string {
	const few = 3
	names := make([]string, 0, few)
	for _, r := range all[:min(few, len(all))] {
		names = append(names, r.Version())
	}
	text := strings.Join(names, ", ")
	if n := len(all) - few; n > 0 {
		text += fmt.Sprintf(" and %d more", n)
	}
	return text
}

func (p *Places) notOut(s Source, open, out []*work, now time.Time) []page.OutInRow {
	w := open[0]
	main := page.OutInRow{Main: true, Sign: signOf(w), Tone: w.at().Tone(), Name: "Not out yet", Says: p.why(s, w), When: since(w, now), Open: w.opens()}
	if w.at().Way() == GivenUp {
		main.Name = "Not out"
	}
	if rel := w.at().Release(); rel.ID() != "" {
		main.Open = rel.Record().Ref()
	}
	rows := []page.OutInRow{main}
	if text, rel := p.late(w); text != "" {
		rows = append(rows, page.OutInRow{Name: "Why not now", Says: text, Open: rel.Record().Ref()})
	}
	if n := len(open) + len(out); n > 1 {
		text := fmt.Sprintf("none of %d branches is out", n)
		if len(out) > 0 {
			text = fmt.Sprintf("%d of %d branches %s out", len(out), n, map[bool]string{true: "is", false: "are"}[len(out) == 1])
		}
		row := page.OutInRow{Name: "So far", Says: text}
		if all := releasesOf(out); len(all) > 0 {
			row.Says, row.Open = text+", in "+versions(all), all[0].Record().Ref()
		}
		rows = append(rows, row)
	}
	return rows
}

func signOf(w *work) string {
	switch w.at().Way() {
	case IsOut:
		return "✓"
	case WaitsForYou:
		return "?"
	case GivenUp:
		return "✗"
	}
	return "◷"
}

func since(w *work, now time.Time) string {
	entry := w.entered()
	at := domain.EntryTime(entry, "stateSince")
	if at.IsZero() {
		at = domain.EntryTime(entry, "handedInAt")
	}
	if at.IsZero() || w.at().Way() == GivenUp {
		return ""
	}
	return "for " + domain.ShortAge(now.Sub(at))
}

// why says where a branch is that is not out, and what it waits for.
func (p *Places) why(s Source, w *work) string {
	reason := p.book.branch(w.entered()).Why()
	switch rel := w.at().Release(); w.at().Way() {
	case IsInWork:
		if rel.ID() == "" {
			return "a release is at work with it"
		}
		text := "in " + rel.Version()
		if far, ok := p.book.ProgressOf(s, rel); ok {
			if far.Waits() {
				text += ", which waits for you"
			}
			text += " · " + far.Now()
		}
		return text
	case GoesNext:
		if rel, ok := p.atWork(w); ok {
			return "ready, goes with the version after " + rel.Version()
		}
		return "ready, goes with the next version"
	case BeingReady:
		if run, ok := p.book.lastRun(w.entered().StringProp("readyRunId")); ok {
			return "is made ready · " + ProgressOf(s.Run(run).Results, domain.RunEnded(run), Usual{}).Now()
		}
		return "is made ready" + with(": ", FirstLine(w.entered().StringProp("reason")))
	case InRepair:
		if rel, ok := p.book.Release(w.last().releaseID()); ok {
			return "went back from " + rel.Version() + with(": ", reason)
		}
		return "went back" + with(": ", reason)
	case GivenUp:
		return "it was given up" + with(": ", reason)
	}
	return w.at().Text() + with(": ", reason)
}

// atWork is the release of the same repo that a run is making.
func (p *Places) atWork(w *work) (Release, bool) {
	for _, r := range p.book.Releases() {
		if r.State() == domain.ReleaseAtWork && r.RepoID() == p.book.RepoOf(w.entered()) {
			return r, true
		}
	}
	return Release{}, false
}

// late is why a branch that is ready is not in the release at work, when that is known.
func (p *Places) late(w *work) (string, Release) {
	rel, ok := p.atWork(w)
	if !ok || w.at().Way() != GoesNext || !domain.EntryTime(w.entered(), "readyAt").After(p.book.Began(rel.prop("runId"))) {
		return "", rel
	}
	return rel.Version() + " began before it was ready", rel
}

// tried are the tries that did not bring it out, the newest first.
func (p *Places) tried(open []*work, now time.Time) []page.OutInRow {
	var found []Part
	for _, w := range open {
		for _, part := range w.all() {
			same := func(o Part) bool {
				return o.releaseID() == part.releaseID() && o.Try() == part.Try() && p.book.Why(o) == p.book.Why(part)
			}
			if !part.in() && !slices.ContainsFunc(found, same) {
				found = append(found, part)
			}
		}
	}
	slices.SortStableFunc(found, func(x, y Part) int { return p.book.older(y, x) })
	var rows []page.OutInRow
	for _, part := range found {
		rel, ok := p.book.Release(part.releaseID())
		if !ok {
			continue
		}
		began := part.Record().CreatedAt
		if at := p.book.Began(part.runID()); !at.IsZero() {
			began = at
		}
		rows = append(rows, page.OutInRow{Sign: "✗", Tone: "crimson", Name: rel.Version(), Says: TryWith(part.Try(), p.book.Why(part)), When: Day(began, now), Open: rel.Record().Ref()})
	}
	return rows
}

func (p *Places) branchRow(w *work, now time.Time) page.OutInRow {
	row := page.OutInRow{Sign: signOf(w), Tone: w.at().Tone(), Name: w.at().Text(), Says: w.title(), When: since(w, now), Open: w.opens()}
	if rel := w.at().Release(); rel.ID() != "" {
		row.Open = rel.Record().Ref()
		if w.isOut() {
			row.Tone, row.When = "emerald", Day(rel.At(), now)
		}
	}
	return row
}
