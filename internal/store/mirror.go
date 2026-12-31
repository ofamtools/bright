package store

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// mirror makes the snapshots of a Store. After a write it reads only what the write touched, and
// makes the next snapshot from the last one and that; when the touched records are not known, it
// reads everything. It belongs to the Refresher, and only the goroutine of that uses it.
type mirror struct {
	store *Store
	last  *Snapshot
	keep  wants        // what was asked for so far
	ask   func(demand) // gets what the snapshots lack; nil when nobody reads more
}

func newMirror(s *Store) *mirror { return &mirror{store: s, last: noSnapshot} }

// asking has the snapshots ask for what they left out.
func (m *mirror) asking(ask func(demand)) *mirror {
	m.ask = ask
	return m
}

// shown is the last snapshot that it made.
func (m *mirror) shown() *Snapshot { return m.last }

// current is true when nothing is missing and nothing was written since.
func (m *mirror) current() bool { return m.last.has(m.store.Epoch()) }

// Refresh takes in what was written since the last call. With an error the snapshot has what could
// be read, or stays as it was when that is nothing, and the next call reads everything again.
func (m *mirror) Refresh(ctx context.Context) (Changes, error) {
	got, err := m.store.readSince(ctx, m.last.Epoch(), m.last.whole(), m.keep.after(m.last))
	if got.failed() {
		m.last = m.last.doubted()
		return Changes{}, err
	}
	m.last = m.last.next(got.asking(m.ask), err == nil)
	return m.last.Changed(), err
}

// catchUp is Refresh when that is quick, and takes in what was read for demands, if anything was. It
// is false, and shows nothing new, when only reading everything would help. That has the demands too.
func (m *mirror) catchUp(ctx context.Context, came *warmed) bool {
	if !came.none() {
		m.keep = m.keep.and(came.demands())
	}
	if !m.last.whole() {
		return false
	}
	// Demands are read beside the writes, so what was written since then is read once more.
	got, ok := m.store.readTouchedSince(ctx, came.since(m.last.Epoch()))
	if ok {
		m.last = m.last.next(got.with(came), true)
	} else if !came.none() {
		m.last = m.last.doubted()
	}
	return ok
}

// storedRow is a record with what decides its place in a list.
type storedRow struct {
	row     int64
	changed string // as it stands in the table: the lists are sorted by the text
	rec     domain.Record
}

func (r storedRow) record() domain.Record { return r.rec }
func (r storedRow) ref() domain.Ref       { return r.rec.Ref() }
func (r storedRow) number() int64         { return r.row }
func (r storedRow) changedAt() string     { return r.changed }

func (r storedRow) compare(other storedRow) int {
	return cmp.Or(strings.Compare(other.changed, r.changed), cmp.Compare(r.row, other.row))
}

func (r storedRow) same(other storedRow) bool {
	return r.compare(other) == 0 && r.rec.Epoch == other.rec.Epoch && r.rec.CreatedAt.Equal(other.rec.CreatedAt) &&
		reflect.DeepEqual(r.rec.Props, other.rec.Props)
}

// rowLists has the records of each noun in the order of the table. A list is never changed in
// place once somebody else has it.
type rowLists map[string][]storedRow

func (l rowLists) add(row storedRow) {
	kind := row.ref().Kind
	at, _ := slices.BinarySearchFunc(l[kind], row, storedRow.compare)
	l[kind] = slices.Insert(l[kind], at, row)
}

func (l rowLists) drop(row storedRow) {
	kind := row.ref().Kind
	if at, ok := slices.BinarySearchFunc(l[kind], row, storedRow.compare); ok {
		l[kind] = slices.Delete(l[kind], at, at+1)
	}
	if len(l[kind]) == 0 {
		delete(l, kind)
	}
}

func (l rowLists) list(q domain.Query) []domain.Record {
	kinds := []string{q.Kind}
	if q.Kind == "" {
		kinds = slices.Sorted(maps.Keys(l))
	}
	return arrange(q, l.matching(q, kinds), l.labelProp)
}

// matching are the records that pass the filters of q, or as many of the first as are enough.
func (l rowLists) matching(q domain.Query, kinds []string) (out []domain.Record) {
	enough := firstOnes(q)
	for _, kind := range kinds {
		for _, row := range l[kind] {
			if rec := row.record(); q.MatchesFilters(rec) {
				if out = append(out, rec); len(out) == enough {
					return out
				}
			}
		}
	}
	return out
}

// labelProp is the property that names a record of a kind.
func (l rowLists) labelProp(kind string) string {
	nouns := l["noun"]
	if i := slices.IndexFunc(nouns, func(row storedRow) bool { return row.ref().ID == kind }); i >= 0 {
		return nouns[i].record().NounSchema().EffectiveLabelProp()
	}
	return domain.Record{}.NounSchema().EffectiveLabelProp()
}

// counts is what Store.CountByKindOptions gives.
func (l rowLists) counts(includeArchived bool) map[string]int {
	counts := map[string]int{}
	for kind, rows := range l {
		for _, row := range rows {
			if includeArchived || !row.record().BoolProp("archived") {
				counts[kind]++
			}
		}
	}
	return counts
}

// reading is what was read for a mirror.
type reading struct {
	epoch   int64
	nothing bool // the database could not even be asked
	some    bool // only the touched records and their relations were read
	touched map[domain.Ref]touch
	rows    []storedRow
	links   []storedLink
	cold    coldRecords // what a reading of everything left out
	came    *warmed     // what was read for demands, or nil
}

func (r reading) upTo() int64            { return r.epoch }
func (r reading) failed() bool           { return r.nothing }
func (r reading) newRows() []storedRow   { return r.rows }
func (r reading) newLinks() []storedLink { return r.links }
func (r reading) touchedOnly() (touched map[domain.Ref]touch, some bool) {
	return r.touched, r.some
}
func (r *reading) addRow(row storedRow)    { r.rows = append(r.rows, row) }
func (r *reading) addLink(link storedLink) { r.links = append(r.links, link) }
func (r *reading) dropLinks()              { r.links = nil }
func (r reading) left() coldRecords        { return r.cold }
func (r reading) demanded() *warmed        { return r.came }

func (r reading) asking(ask func(demand)) reading {
	r.cold = r.cold.asking(ask)
	return r
}

func (r reading) with(came *warmed) reading {
	r.came = came
	return r
}

// sortLinks puts relations of several readings in the order of one, each once.
func (r *reading) sortLinks() {
	slices.SortFunc(r.links, storedLink.compare)
	r.links = slices.CompactFunc(r.links, func(a, b storedLink) bool { return a.key() == b.key() })
}

// mostTouched is how many records are read one by one. For more, it is quicker to read all.
const mostTouched = 200

// readSince reads what was written after an epoch, or everything when sound is false or nobody
// knows what was written. The epoch and the records belong together: who writes holds the lock
// from before the epoch moves until the write is done, and beginReadAt takes both under that lock.
// Everything is without what a window leaves out, but with what keep has.
func (s *Store) readSince(ctx context.Context, epoch int64, sound bool, keep wants) (reading, error) {
	var now int64
	var touched map[domain.Ref]touch
	few := false
	db, done, err := s.beginReadAt(ctx, func(at int64) {
		if now = at; sound {
			touched, few = s.fewTouchedLocked(epoch, at)
		}
	})
	if err != nil {
		return reading{nothing: true}, err
	}
	defer done()
	if few {
		if some, ok := db.readTouched(ctx, now, touched); ok {
			return some, nil
		}
	}
	return db.readAll(ctx, now, keep)
}

// readTouchedSince is readSince when it is known what was written, and little enough.
func (s *Store) readTouchedSince(ctx context.Context, epoch int64) (reading, bool) {
	var now int64
	var touched map[domain.Ref]touch
	few := false
	db, done, err := s.beginReadAt(ctx, func(at int64) {
		now = at
		touched, few = s.fewTouchedLocked(epoch, at)
	})
	if err != nil {
		return reading{}, false
	}
	defer done()
	if !few {
		return reading{}, false
	}
	return db.readTouched(ctx, now, touched)
}

// fewTouchedLocked is what was written after an epoch. It is false when nobody knows, or when that
// is too much to read one by one.
func (s *Store) fewTouchedLocked(epoch, now int64) (map[domain.Ref]touch, bool) {
	touched, ok := s.changes.since(epoch, now)
	return touched, ok && len(touched) <= mostTouched
}

func (t tables) readTouched(ctx context.Context, now int64, touched map[domain.Ref]touch) (reading, bool) {
	rows, links, err := t.touchedRows(ctx, touched)
	return reading{epoch: now, some: true, touched: touched, rows: rows, links: links}, err == nil
}

func (t tables) touchedRows(ctx context.Context, touched map[domain.Ref]touch) (rows []storedRow, links []storedLink, err error) {
	for _, what := range sortedTouches(touched) {
		ref := what.on()
		if what.hasRecord() {
			err := t.eachRecord(ctx, `kind=? AND id=?`, []any{ref.Kind, ref.ID}, func(row storedRow, err error) error {
				rows = append(rows, row)
				return err
			})
			if err != nil {
				return nil, nil, err
			}
		}
		where, args := " WHERE from_kind=? AND from_id=?", []any{ref.Kind, ref.ID}
		if what.hasAround() {
			where, args = where+" OR to_kind=? AND to_id=?", append(args, ref.Kind, ref.ID)
		}
		if err := t.eachLink(ctx, where, args, func(link storedLink) { links = append(links, link) }); err != nil {
			return nil, nil, err
		}
	}
	return rows, links, nil
}
