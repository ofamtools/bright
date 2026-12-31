package store

import (
	"fmt"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// A window does not need every record from the start: old documents, captured files and what is
// archived are most of a database, and few of them are ever looked at. What a Snapshot leaves out
// at first is cold. It knows the names of all cold records, so counts are right and nobody takes
// one that is not read yet for one that is not there. Whoever asks a Snapshot for a cold record
// gets what is there at once, and the Refresher reads the rest in the background (refresher.go).

// ErrStillReading is for a record that is there, but that the window has not read yet. It is an
// ErrNotFound too. The next snapshots have the record.
var ErrStillReading = fmt.Errorf("%w yet: it is still being read", ErrNotFound)

// demand is what somebody asked a snapshot for and it did not have: a record with its relations, or
// without an ID a whole noun.
type demand struct {
	ref      domain.Ref
	archived bool // of a noun: the archived records too
}

func demandKind(kind string, archived bool) demand {
	return demand{ref: domain.Ref{Kind: kind}, archived: archived}
}
func demandRef(ref domain.Ref) demand { return demand{ref: ref} }

func (d demand) on() domain.Ref     { return d.ref }
func (d demand) wholeNoun() bool    { return d.ref.ID == "" }
func (d demand) withArchived() bool { return d.archived }

// coldRecords is what a Snapshot leaves out. Nobody changes one: loading a record gives another.
type coldRecords struct {
	rows   shards[domain.Ref, bool] // the records that are there and not read, and whether they are archived
	links  shards[domain.Ref, bool] // the records some of whose relations are not read
	counts map[string]coldCount     // how many of rows each noun has
	ask    func(demand)             // never waits; nil when nobody reads more
}

type coldCount struct{ active, archived int }

func (c coldCount) and(archived bool, more int) coldCount {
	if archived {
		return coldCount{active: c.active, archived: c.archived + more}
	}
	return coldCount{active: c.active + more, archived: c.archived}
}

func (c coldCount) sum(includeArchived bool) int {
	if includeArchived {
		return c.active + c.archived
	}
	return c.active
}

// coldRow is a record of which only the name is read.
type coldRow struct {
	of       domain.Ref
	archived bool
}

func (r coldRow) ref() domain.Ref  { return r.of }
func (r coldRow) isArchived() bool { return r.archived }

func newColdRecords(rows []coldRow, linked []domain.Ref) coldRecords {
	c := coldRecords{counts: map[string]coldCount{}}
	byRef, links := c.rows.edit(), c.links.edit()
	for _, row := range rows {
		ref := row.ref()
		byRef.set(ref, row.isArchived())
		c.counts[ref.Kind] = c.counts[ref.Kind].and(row.isArchived(), 1)
	}
	for _, ref := range linked {
		links.set(ref, true)
	}
	c.rows, c.links = byRef.done(), links.done()
	return c
}

func (c coldRecords) asking(ask func(demand)) coldRecords {
	c.ask = ask
	return c
}

// want asks for more. It never waits, so a frame can call it.
func (c coldRecords) want(d demand) {
	if c.ask != nil {
		c.ask(d)
	}
}

func (c coldRecords) has(ref domain.Ref) bool {
	_, cold := c.rows.get(ref)
	return cold
}

// hasLinksOf is true when some relations of a record are not read.
func (c coldRecords) hasLinksOf(ref domain.Ref) bool {
	_, cold := c.links.get(ref)
	return cold
}

// some is true when records of a noun are not read, or of any noun when kind is empty.
func (c coldRecords) some(kind string, includeArchived bool) bool {
	if kind != "" {
		return c.counts[kind].sum(includeArchived) > 0
	}
	for _, count := range c.counts {
		if count.sum(includeArchived) > 0 {
			return true
		}
	}
	return false
}

func (c coldRecords) addTo(counts map[string]int, includeArchived bool) {
	for kind, count := range c.counts {
		if n := count.sum(includeArchived); n > 0 {
			counts[kind] += n
		}
	}
}

// without is the same after these records, and all relations of those in linked, were read.
func (c coldRecords) without(rows, linked []domain.Ref) coldRecords {
	if rows = slices.DeleteFunc(slices.Clone(rows), func(ref domain.Ref) bool { return !c.has(ref) }); len(rows) > 0 {
		byRef := c.rows.edit()
		c.counts = maps.Clone(c.counts)
		for _, ref := range rows {
			if archived, still := byRef.get(ref); still {
				byRef.drop(ref)
				c.counts[ref.Kind] = c.counts[ref.Kind].and(archived, -1)
			}
		}
		c.rows = byRef.done()
	}
	if linked = slices.DeleteFunc(slices.Clone(linked), func(ref domain.Ref) bool { return !c.hasLinksOf(ref) }); len(linked) > 0 {
		links := c.links.edit()
		for _, ref := range linked {
			links.drop(ref)
		}
		c.links = links.done()
	}
	return c
}

// warmed is what was read for some demands, as it was at one epoch.
type warmed struct {
	asked []demand
	epoch int64
	rows  []storedRow
	links []storedLink
	known map[domain.Ref]bool // the records of which all relations are in links
}

func newWarmed(asked []demand, epoch int64) *warmed {
	return &warmed{asked: asked, epoch: epoch, known: map[domain.Ref]bool{}}
}

func (w *warmed) none() bool             { return w == nil }
func (w *warmed) demands() []demand      { return w.asked }
func (w *warmed) newRows() []storedRow   { return w.rows }
func (w *warmed) newLinks() []storedLink { return w.links }
func (w *warmed) linked() []domain.Ref   { return slices.Collect(maps.Keys(w.known)) }

// since is the epoch after which writes have to be looked at again, when a snapshot of the given
// epoch takes this in.
func (w *warmed) since(epoch int64) int64 {
	if w.none() {
		return epoch
	}
	return min(epoch, w.epoch)
}

func (w *warmed) knows(ref domain.Ref) { w.known[ref] = true }
func (w *warmed) addRow(row storedRow) {
	w.rows = append(w.rows, row)
	w.knows(row.ref())
}

// addLink leaves out the relations of records that were not asked for.
func (w *warmed) addLink(link storedLink) {
	if slices.ContainsFunc(link.ends(), func(ref domain.Ref) bool { return w.known[ref] }) {
		w.links = append(w.links, link)
	}
}

// warm takes in what was read for demands. What the snapshot has already stays as it is.
func (s *Snapshot) warm(got *warmed) (records []domain.Ref, related []domain.Relation) {
	if got.none() {
		return nil, nil
	}
	came, byRef := map[string][]storedRow{}, s.byRef.edit()
	for _, row := range got.newRows() {
		ref := row.ref()
		if _, had := byRef.get(ref); had {
			continue
		}
		byRef.set(ref, row)
		s.marked += activeMarked(row.record())
		came[ref.Kind], records = append(came[ref.Kind], row), append(records, ref)
	}
	s.byRef, s.rows = byRef.done(), s.rows.with(came)
	s.cold = s.cold.without(records, got.linked())
	s.links, related = s.links.with(got.newLinks())
	return records, related
}

// with is the lists with many more records at once.
func (l rowLists) with(more map[string][]storedRow) rowLists {
	next := maps.Clone(l)
	for kind, rows := range more {
		next[kind] = append(slices.Clone(l[kind]), rows...)
		slices.SortFunc(next[kind], storedRow.compare)
	}
	return next
}

// with is the index with more relations. Those that it has already are left out.
func (x linkIndex) with(more []storedLink) (next linkIndex, came []domain.Relation) {
	have, looked := map[linkKey]bool{}, map[domain.Ref]bool{}
	var fresh []*storedLink
	at := map[domain.Ref][]*storedLink{}
	for _, link := range more {
		if from := link.relation().From; !looked[from] {
			looked[from] = true
			for _, old := range x.from(from) {
				have[old.key()] = true
			}
		}
		if have[link.key()] {
			continue
		}
		have[link.key()] = true
		fresh, came = append(fresh, &link), append(came, link.relation())
		for _, end := range link.ends() {
			at[end] = append(at[end], &link)
		}
	}
	if len(fresh) == 0 {
		return x, nil
	}
	byRef := x.byRef.edit()
	for end, links := range at {
		old, _ := byRef.get(end)
		all := append(slices.Clone(old), links...)
		slices.SortFunc(all, compareLinks)
		byRef.set(end, all)
	}
	return linkIndex{byRef: byRef.done(), list: x.list.with(nil, fresh)}, came
}

// holds is true when the record is read.
func (s *Snapshot) holds(ref domain.Ref) bool {
	_, ok := s.byRef.get(ref)
	return ok
}

// answers is true when every record is read that the query can be about.
func (s *Snapshot) answers(q domain.Query) bool { return !s.cold.some(q.Kind, looksAtArchived(q)) }

// linksKnown is true when all relations of a record are read.
func (s *Snapshot) linksKnown(ref domain.Ref) bool { return !s.cold.hasLinksOf(ref) }

// askFor has a cold record, and its relations, read in the background.
func (s *Snapshot) askFor(ref domain.Ref) {
	if ref = s.follow(ref); ref.ID != "" && (s.cold.has(ref) || s.cold.hasLinksOf(ref)) {
		s.cold.want(demandRef(ref))
	}
}

// askForList has what a query lacks read in the background. A query for all nouns takes what is
// there: every frame that marks dots asks for that, and it would load the whole database.
func (s *Snapshot) askForList(q domain.Query) {
	if q.Kind != "" && !s.answers(q) {
		s.cold.want(demandKind(q.Kind, looksAtArchived(q)))
	}
}

// find is look for a window: what is cold is asked for.
func (s *Snapshot) find(ref domain.Ref) (domain.Record, error) {
	rec, err := s.look(ref)
	if err == ErrStillReading {
		s.askFor(ref)
	}
	return rec, err
}

// looksAtArchived is true when Query.MatchesFilters lets archived records through.
func looksAtArchived(q domain.Query) bool {
	return q.IncludeArchived || q.Filters["archived"] != "" || domain.ConditionsMentionField(q.Conditions, "archived")
}
