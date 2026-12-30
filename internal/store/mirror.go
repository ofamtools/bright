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

// mirror has all records and relations in memory. After a write it reads only what the write
// touched, and changes only the entries of its indexes that this is about; when the touched
// records are not known, it reads everything. Its lists have the order of the tables.
//
// It belongs to memory, which locks it. The records are shared by all who got them, so nobody may
// write to their properties.
type mirror struct {
	store    *Store
	epoch    int64
	sound    bool // the last reading had no mistake, so the next one can go on from it
	rows     rowLists
	byRef    map[domain.Ref]storedRow
	settings map[string]domain.Record // by ID, without the archived ones; never changed in place
	links    *linkIndex
	written  map[domain.Ref]int64 // the epoch at which a write last named the record, after loaded
	loaded   int64                // the epoch of the last time that everything was read
}

func newMirror(s *Store) *mirror {
	m := &mirror{store: s}
	m.forget()
	return m
}

func (m *mirror) forget() {
	m.rows, m.byRef, m.settings = rowLists{}, map[domain.Ref]storedRow{}, map[string]domain.Record{}
	m.links = newLinkIndex(nil)
	m.written, m.loaded = map[domain.Ref]int64{}, m.epoch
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

// Epoch is the epoch of the store that the mirror shows.
func (m *mirror) Epoch() int64 { return m.epoch }

// current is true when nothing is missing and nothing was written since.
func (m *mirror) current() bool { return m.sound && m.epoch == m.store.Epoch() }

// Refresh takes in what was written since the last call. With an error the mirror has what
// could be read, and the next call reads everything again.
func (m *mirror) Refresh(ctx context.Context) (Changes, error) {
	got, err := m.store.readSince(ctx, m.epoch, m.sound)
	return m.take(got, err == nil), err
}

// catchUp is Refresh when that is quick. It is false, and leaves the mirror as it is, when only
// reading everything would help.
func (m *mirror) catchUp(ctx context.Context) (Changes, bool) {
	if !m.sound {
		return Changes{}, false
	}
	got, ok := m.store.readTouchedSince(ctx, m.epoch)
	if !ok {
		return Changes{}, false
	}
	return m.take(got, true), true
}

func (m *mirror) take(got reading, sound bool) Changes {
	m.epoch, m.sound = got.upTo(), sound
	if touched, some := got.touchedOnly(); some {
		return Changes{records: m.takeRows(touched, got.newRows()), links: m.links.take(touched, got.newLinks())}
	}
	m.forget()
	for _, row := range got.newRows() {
		m.rows[row.ref().Kind] = append(m.rows[row.ref().Kind], row)
		m.byRef[row.ref()] = row
		noteSetting(m.settings, row.ref(), row.record(), true)
	}
	for _, rows := range m.rows {
		slices.SortFunc(rows, storedRow.compare)
	}
	m.links = newLinkIndex(got.newLinks())
	return Changes{whole: true}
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

// takeRows puts the records that were read in place of the touched ones. The lists that others
// got before stay as they are.
func (m *mirror) takeRows(touched map[domain.Ref]touch, read []storedRow) (changed []domain.Ref) {
	fresh := make(map[domain.Ref]storedRow, len(read))
	for _, row := range read {
		fresh[row.ref()] = row
	}
	own := map[string]bool{} // the kinds whose list is a copy already
	for _, t := range sortedTouches(touched) {
		if !t.hasRecord() {
			continue
		}
		ref := t.on()
		m.written[ref] = m.epoch
		old, had := m.byRef[ref]
		now, has := fresh[ref]
		if had == has && (!had || old.same(now)) {
			continue
		}
		changed = append(changed, ref)
		if !own[ref.Kind] {
			own[ref.Kind], m.rows[ref.Kind] = true, slices.Clone(m.rows[ref.Kind])
			if ref.Kind == "setting" {
				m.settings = maps.Clone(m.settings)
			}
		}
		if had {
			m.rows.drop(old)
			delete(m.byRef, ref)
		}
		if has {
			m.rows.add(now)
			m.byRef[ref] = now
		}
		noteSetting(m.settings, ref, now.record(), has)
	}
	return changed
}

// Record is a record, archived or not.
func (m *mirror) Record(ref domain.Ref) (domain.Record, bool) {
	row, ok := m.byRef[ref]
	return row.record(), ok
}

// writtenAt moves when a write names the record, also one that leaves it as it was.
func (m *mirror) writtenAt(ref domain.Ref) int64 { return max(m.loaded, m.written[ref]) }

// look is what Store.Get gives for a record of the table, or for the noun of a side table. A
// current mirror has every record, so what it does not have is not there: nobody has to ask again.
func (m *mirror) look(ref domain.Ref) (domain.Record, error) {
	if rec, ok := m.Record(m.moved(ref)); ok {
		return rec, nil
	}
	if ref.Kind == "noun" {
		return sideNounRecord(ref.ID)
	}
	return domain.Record{}, ErrNotFound
}

// moved is what Store.movedLocked gives.
func (m *mirror) moved(ref domain.Ref) domain.Ref {
	if ref.Kind != "question" {
		return ref
	}
	if _, ok := m.byRef[ref]; ok {
		return ref
	}
	if decision := (domain.Ref{Kind: "decision", ID: ref.ID}); m.has(decision) {
		return decision
	}
	return ref
}

func (m *mirror) has(ref domain.Ref) bool { _, ok := m.byRef[ref]; return ok }

// Links are the relations that start or end at a record, the newest first. The slice is the
// caller's own.
func (m *mirror) Links(ref domain.Ref) []domain.Relation { return m.links.of(ref) }

// Relations are all relations, the newest first. When they change, the next call gives another
// slice and leaves this one as it is.
func (m *mirror) Relations() []domain.Relation { return m.links.all() }

// List is what Store.List gives. The slice is the caller's own.
func (m *mirror) List(q domain.Query) []domain.Record { return m.rows.list(q) }

// lists and settingsByID stay as they are when the mirror goes on.
func (m *mirror) lists() rowLists                        { return maps.Clone(m.rows) }
func (m *mirror) settingsByID() map[string]domain.Record { return m.settings }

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
	some    bool // only the touched records and their relations were read
	touched map[domain.Ref]touch
	rows    []storedRow
	links   []storedLink
}

func (r reading) upTo() int64            { return r.epoch }
func (r reading) newRows() []storedRow   { return r.rows }
func (r reading) newLinks() []storedLink { return r.links }
func (r reading) touchedOnly() (touched map[domain.Ref]touch, some bool) {
	return r.touched, r.some
}
func (r *reading) addRow(row storedRow)    { r.rows = append(r.rows, row) }
func (r *reading) addLink(link storedLink) { r.links = append(r.links, link) }
func (r *reading) dropLinks()              { r.links = nil }

// mostTouched is how many records are read one by one. For more, it is quicker to read all.
const mostTouched = 200

// readSince reads what was written after an epoch, or everything when sound is false or nobody
// knows what was written. The epoch and the records belong together: who writes holds the lock
// from before the epoch moves until the write is done, and beginReadAt takes both under that lock.
func (s *Store) readSince(ctx context.Context, epoch int64, sound bool) (reading, error) {
	var now int64
	var touched map[domain.Ref]touch
	few := false
	db, done, err := s.beginReadAt(ctx, func(at int64) {
		if now = at; sound {
			touched, few = s.fewTouchedLocked(epoch, at)
		}
	})
	if err != nil {
		return reading{epoch: s.Epoch()}, err
	}
	defer done()
	if few {
		if some, ok := db.readTouched(ctx, now, touched); ok {
			return some, nil
		}
	}
	all := reading{epoch: now}
	var bad error // one record that can not be read does not take the others away
	err = db.eachRecord(ctx, `1`, nil, func(row storedRow, err error) error {
		if err != nil {
			bad = cmp.Or(bad, err)
			return nil
		}
		all.addRow(row)
		return nil
	})
	if err = cmp.Or(err, bad); err != nil {
		return all, err
	}
	err = db.eachLink(ctx, "", nil, all.addLink)
	if err != nil {
		all.dropLinks()
	}
	return all, err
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
