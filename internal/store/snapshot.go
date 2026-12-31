package store

import (
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// Snapshot is all records and relations of a Store as they were at one moment. Nobody changes one:
// a write gives another, which shares with it everything that the write left alone. So any number
// of goroutines read one at the same time, without a lock, and nobody waits for a write.
//
// The records and relations are shared by all who got them, so nobody may write to their
// properties. Whoever wants to, asks the Store, which gives away copies.
type Snapshot struct {
	epoch    int64
	sound    bool // the reading had no mistake, so the next one can go on from it
	err      error
	rows     rowLists
	byRef    shards[domain.Ref, storedRow]
	settings map[string]domain.Record // by ID, without the archived ones
	marked   int                      // how many non-archived warm records have marked=true
	links    linkIndex
	cold     coldRecords // what is there and not read

	// A number says which snapshot it was, and not which epoch: after a mistake, everything can be
	// read again at the same epoch.
	number   int64
	versions map[string]int64          // by noun, the snapshot that has other records or relations of it
	written  shards[domain.Ref, int64] // the snapshot after the last write that named the record
	loaded   int64                     // the last snapshot for which everything was read
	moved    int64                     // the last snapshot that is not the same as the one before
	steps    changeSteps

	base *Snapshot // the saved one, when this one shows open writes too
}

// noSnapshot is what there is before anything was read.
var noSnapshot = &Snapshot{links: newLinkIndex(nil)}

// next is the snapshot after a reading.
func (s *Snapshot) next(got reading, err error) *Snapshot {
	sound := err == nil
	touched, some := got.touchedOnly()
	if !some {
		return s.anew(got, err)
	}
	n := *s
	n.epoch, n.sound, n.err, n.number = got.upTo(), sound, err, s.number+1
	came, linked := n.warm(got.demanded())
	records := n.takeRows(touched, got.newRows())
	links, related := n.links.take(touched, got.newLinks())
	n.links = links
	n.note(slices.Concat(came, records), slices.Concat(linked, related))
	return &n
}

// note says what is another than in the snapshot before, whose versions and steps this one has.
func (s *Snapshot) note(records []domain.Ref, related []domain.Relation) {
	if len(records)+len(related) > 0 {
		s.moved, s.versions = s.number, maps.Clone(s.versions)
		for _, ref := range records {
			s.versions[ref.Kind] = s.number
		}
		for _, rel := range related {
			s.versions[rel.From.Kind] = s.number
		}
	}
	s.steps = s.steps.and(s.number, Changes{}.and(Changes{records: records, links: related}))
}

// anew is a snapshot of all that there is. Everything in it can be another than before.
func (s *Snapshot) anew(got reading, err error) *Snapshot {
	n := &Snapshot{
		epoch: got.upTo(), sound: err == nil, err: err, rows: rowLists{}, settings: map[string]domain.Record{}, links: newLinkIndex(got.newLinks()), cold: got.left(),
		number: s.number + 1, loaded: s.number + 1, moved: s.number + 1, versions: map[string]int64{}, steps: startSteps(s.number + 1),
	}
	byRef := n.byRef.edit()
	for _, row := range got.newRows() {
		rec := row.record()
		n.rows[row.ref().Kind] = append(n.rows[row.ref().Kind], row)
		byRef.set(row.ref(), row)
		noteSetting(n.settings, row.ref(), rec, true)
		n.marked += activeMarked(rec)
	}
	n.byRef = byRef.done()
	for _, rows := range n.rows {
		slices.SortFunc(rows, storedRow.compare)
	}
	return n
}

// doubted is the same snapshot, for when nothing could be read after it.
func (s *Snapshot) doubted(err error) *Snapshot {
	n := *s
	n.sound = false
	n.err = err
	if err != nil {
		n.number = s.number + 1
	}
	return &n
}

// Err is the refresh failure carried by this snapshot, if any.
func (s *Snapshot) Err() error { return s.err }

// takeRows puts the records that were read in place of the touched ones. What the snapshot before
// has stays as it is.
func (s *Snapshot) takeRows(touched map[domain.Ref]touch, read []storedRow) (changed []domain.Ref) {
	fresh := make(map[domain.Ref]storedRow, len(read))
	for _, row := range read {
		fresh[row.ref()] = row
	}
	byRef, written := s.byRef.edit(), s.written.edit()
	own := map[string]bool{} // the kinds whose list is a copy already
	var named, linked, gone []domain.Ref
	for _, t := range sortedTouches(touched) {
		ref := t.on()
		if t.hasAround() {
			linked = append(linked, ref)
		}
		if !t.hasRecord() {
			continue
		}
		named = append(named, ref)
		written.set(ref, s.number)
		old, had := byRef.get(ref)
		now, has := fresh[ref]
		if !had && !has && s.cold.has(ref) {
			gone = append(gone, ref) // the counts are others
		}
		if had == has && (!had || old.same(now)) {
			continue
		}
		if len(changed) == 0 {
			s.rows = maps.Clone(s.rows)
		}
		changed = append(changed, ref)
		if !own[ref.Kind] {
			own[ref.Kind], s.rows[ref.Kind] = true, slices.Clone(s.rows[ref.Kind])
			if ref.Kind == "setting" {
				s.settings = maps.Clone(s.settings)
			}
		}
		if had {
			s.marked -= activeMarked(old.record())
			s.rows.drop(old)
			byRef.drop(ref)
		}
		if has {
			s.marked += activeMarked(now.record())
			s.rows.add(now)
			byRef.set(ref, now)
		}
		noteSetting(s.settings, ref, now.record(), has)
	}
	s.byRef, s.written = byRef.done(), written.done()
	s.cold = s.cold.without(named, linked)
	return append(changed, gone...)
}

// activeMarked is 1 when rec is non-archived and marked, else 0.
func activeMarked(rec domain.Record) int {
	if rec.BoolProp("archived") || !domain.IsMarked(rec) {
		return 0
	}
	return 1
}

// noteSetting keeps the index of settings true to one record.
func noteSetting(settings map[string]domain.Record, ref domain.Ref, rec domain.Record, has bool) {
	if ref.Kind != "setting" {
		return
	}
	if has && !rec.BoolProp("archived") {
		settings[ref.ID] = rec
	} else {
		delete(settings, ref.ID)
	}
}

// Epoch is the epoch of the Store that this shows.
func (s *Snapshot) Epoch() int64 { return s.epoch }

// Number is another in every snapshot, also when only an open write came or went. It only grows, and
// is for whoever keeps something that was made of all of it.
func (s *Snapshot) Number() int64 { return s.number }

// Version is a number that is another as soon as one of these nouns has another record, or a
// relation that starts at one of its records came or went. It only grows, and a write to any other
// noun leaves it alone. Without a noun it is about all of them.
func (s *Snapshot) Version(kinds ...string) int64 {
	if len(kinds) == 0 {
		return s.moved
	}
	version := s.loaded
	for _, kind := range kinds {
		version = max(version, s.versions[kind])
	}
	return version
}

// Record is a record, archived or not. One that is not read yet is in a later snapshot.
func (s *Snapshot) Record(ref domain.Ref) (domain.Record, bool) {
	row, ok := s.byRef.get(ref)
	if !ok {
		s.askFor(ref)
	}
	return row.record(), ok
}

// PeekActive returns a warm non-archived record without triggering background loading of cold records.
func (s *Snapshot) PeekActive(ref domain.Ref) (domain.Record, bool) {
	row, ok := s.byRef.get(ref)
	if !ok {
		return domain.Record{}, false
	}
	rec := row.record()
	if rec.BoolProp("archived") {
		return domain.Record{}, false
	}
	return rec, true
}

// ActiveOf returns warm non-archived records of kind matching keep (or all active if keep is nil),
// without triggering background loading of cold records.
func (s *Snapshot) ActiveOf(kind string, keep func(domain.Record) bool) []domain.Record {
	rows := s.rows[kind]
	if len(rows) == 0 {
		return nil
	}
	var out []domain.Record
	for _, row := range rows {
		rec := row.record()
		if rec.BoolProp("archived") {
			continue
		}
		if keep == nil || keep(rec) {
			out = append(out, rec)
		}
	}
	return out
}

// ForEachActive visits warm non-archived records of kind in canonical snapshot order,
// without allocating a slice or triggering background loading of cold records.
func (s *Snapshot) ForEachActive(kind string, fn func(domain.Record)) {
	for _, row := range s.rows[kind] {
		rec := row.record()
		if !rec.BoolProp("archived") {
			fn(rec)
		}
	}
}

// MarkedCount returns the number of warm non-archived records with marked=true.
func (s *Snapshot) MarkedCount() int { return s.marked }

// List is what Store.List gives for nouns whose records are in the table of records, and for a
// query without conditions. What is not read yet comes with a later snapshot; without a noun, the
// list has only what is read. The slice is the caller's own.
func (s *Snapshot) List(q domain.Query) []domain.Record {
	s.askForList(q)
	return s.rows.list(q)
}

// Links are the relations that start or end at a record, the newest first. Those that are not read
// yet come with a later snapshot. The slice is the caller's own.
func (s *Snapshot) Links(ref domain.Ref) []domain.Relation {
	if !s.linksKnown(ref) {
		s.askFor(ref)
	}
	return s.linksOf(ref)
}

func (s *Snapshot) linksOf(ref domain.Ref) []domain.Relation { return s.links.of(ref) }

// Relations are all relations that are read, the newest first. Everybody gets the same slice.
func (s *Snapshot) Relations() []domain.Relation { return s.links.all() }

// Setting is a setting that is not archived.
func (s *Snapshot) Setting(id string) (domain.Record, bool) {
	rec, ok := s.settings[id]
	return rec, ok
}

// Counts are the records of each noun, also of those that are not read yet.
func (s *Snapshot) Counts(includeArchived bool) map[string]int {
	counts := s.rows.counts(includeArchived)
	s.cold.addTo(counts, includeArchived)
	return counts
}

// Changed is what is another than in the snapshot before.
func (s *Snapshot) Changed() Changes { return s.steps.after(s.number - 1) }

// since is what is another than in an older snapshot.
func (s *Snapshot) since(older *Snapshot) Changes {
	if older == s {
		return Changes{}
	}
	return s.steps.after(older.which())
}

func (s *Snapshot) which() int64 { return s.number }

// whole is true when the reading had no mistake: what this does not have is not there.
func (s *Snapshot) whole() bool { return s.sound }

// has is true when it shows every write up to this epoch.
func (s *Snapshot) has(epoch int64) bool { return s.sound && s.epoch >= epoch }

// writtenAt moves when a write names the record, also one that leaves it as it was.
func (s *Snapshot) writtenAt(ref domain.Ref) int64 {
	if s.base != nil {
		return s.base.writtenAt(ref) // the history has only what is saved
	}
	at, _ := s.written.get(ref)
	return max(s.loaded, at)
}

// linkedAt moves when a saved relation that starts at a record of the noun is another.
func (s *Snapshot) linkedAt(kind string) int64 {
	if s.base != nil {
		return s.base.linkedAt(kind)
	}
	return s.Version(kind)
}

func (s *Snapshot) lists() rowLists { return s.rows }

// look is what Store.Get gives for a record of the table, or for the noun of a side table. A whole
// snapshot has the name of every record, so what it does not know is not there: nobody has to ask
// again. For one that is not read yet the tables have to answer.
func (s *Snapshot) look(ref domain.Ref) (domain.Record, error) {
	at := s.follow(ref)
	if row, ok := s.byRef.get(at); ok {
		return row.record(), nil
	}
	if s.cold.has(at) {
		return domain.Record{}, ErrStillReading
	}
	if ref.Kind == "noun" {
		return sideNounRecord(ref.ID)
	}
	return domain.Record{}, ErrNotFound
}

// follow is what Store.movedLocked gives.
func (s *Snapshot) follow(ref domain.Ref) domain.Ref {
	if ref.Kind != "question" {
		return ref
	}
	if s.holds(ref) || s.cold.has(ref) {
		return ref
	}
	decision := domain.Ref{Kind: "decision", ID: ref.ID}
	if s.holds(decision) || s.cold.has(decision) {
		return decision
	}
	return ref
}

// maxSteps is how many snapshots a window can miss and still hear what is another.
const maxSteps = 1024

// changeSteps is what the last snapshots changed. Snapshots share the list: each sees only as much
// of it as there was, and only the newest one is added to.
type changeSteps struct {
	from int64 // what changed after this snapshot is known
	list []changeStep
}

type changeStep struct {
	number int64
	what   Changes
}

func (c changeStep) at() int64        { return c.number }
func (c changeStep) changes() Changes { return c.what }

func startSteps(number int64) changeSteps { return changeSteps{from: number} }

// apart is the same list for somebody else to go on with.
func (c changeSteps) apart() changeSteps {
	return changeSteps{from: c.from, list: slices.Clip(c.list)}
}

func (c changeSteps) and(number int64, what Changes) changeSteps {
	if len(c.list) >= maxSteps {
		cut := maxSteps / 2
		c.from, c.list = c.list[cut-1].at(), slices.Clone(c.list[cut:])
	}
	c.list = append(c.list, changeStep{number: number, what: what})
	return c
}

func (c changeSteps) after(number int64) (all Changes) {
	if number < c.from {
		return Changes{whole: true}
	}
	at, _ := slices.BinarySearchFunc(c.list, number+1, func(step changeStep, n int64) int { return int(step.at() - n) })
	for _, step := range c.list[at:] {
		all = all.and(step.changes())
	}
	return all
}
