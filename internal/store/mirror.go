package store

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Mirror has all records and relations in memory, for a window that asks at every frame. After
// a write it reads only what the write touched; when that is not known, it reads everything.
// Its lists are those of Store.List and Store.AllRelations, in the same order.
//
// One goroutine uses it. The records are shared by all who got them, so nobody may write to
// their properties.
type Mirror struct {
	store     *Store
	epoch     int64
	sound     bool // the last reading had no mistake, so the next one can go on from it
	rows      map[string][]storedRow
	relations []domain.Relation
	made      []string // when each relation was made, as it stands in the table
}

// NewMirror makes one that has read nothing yet.
func (s *Store) NewMirror() *Mirror { return &Mirror{store: s, rows: map[string][]storedRow{}} }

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

// storedLink is a relation with what decides its place: the newest first.
type storedLink struct {
	made string
	rel  domain.Relation
}

func (l storedLink) madeAt() string            { return l.made }
func (l storedLink) relation() domain.Relation { return l.rel }

func (l storedLink) compare(other storedLink) int {
	return cmp.Or(strings.Compare(other.made, l.made), l.key().compare(other.key()))
}

func (l storedLink) key() linkKey { return linkKey{l.rel.From, l.rel.Edge, l.rel.To} }

func (l storedLink) same(other storedLink) bool {
	return l.made == other.made && reflect.DeepEqual(l.rel.Meta, other.rel.Meta)
}

// linkKey is what there can be only one relation of.
type linkKey struct {
	from domain.Ref
	edge string
	to   domain.Ref
}

func (k linkKey) compare(other linkKey) int {
	return cmp.Or(compareRefs(k.from, other.from), strings.Compare(k.edge, other.edge), compareRefs(k.to, other.to))
}

func compareRefs(a, b domain.Ref) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID))
}

// Epoch is the epoch of the store that the mirror shows.
func (m *Mirror) Epoch() int64 { return m.epoch }

// Refresh takes in what was written since the last call. With an error the mirror has what
// could be read, and the next call reads everything again.
func (m *Mirror) Refresh(ctx context.Context) (Changes, error) {
	got, err := m.store.readSince(ctx, m.epoch, m.sound)
	m.epoch, m.sound = got.upTo(), err == nil
	if touched, some := got.touchedOnly(); some {
		records := m.takeRows(touched, got.newRows())
		return Changes{records: records, links: m.takeLinks(touched, got.newLinks())}, nil
	}
	m.rows = map[string][]storedRow{}
	for _, row := range got.newRows() {
		kind := row.ref().Kind
		m.rows[kind] = append(m.rows[kind], row)
	}
	for _, rows := range m.rows {
		slices.SortFunc(rows, storedRow.compare)
	}
	links := got.newLinks()
	m.relations, m.made = make([]domain.Relation, len(links)), make([]string, len(links))
	for i, link := range links {
		m.relations[i], m.made[i] = link.relation(), link.madeAt()
	}
	return Changes{whole: true}, err
}

// takeRows puts the records that were read in place of the touched ones. The lists that others
// got before stay as they are.
func (m *Mirror) takeRows(touched map[domain.Ref]touch, read []storedRow) (changed []domain.Ref) {
	fresh := make(map[domain.Ref]storedRow, len(read))
	for _, row := range read {
		fresh[row.ref()] = row
	}
	kinds := map[string]bool{}
	for _, t := range sortedTouches(touched) {
		if !t.hasRecord() {
			continue
		}
		old, had := m.find(t.on())
		now, has := fresh[t.on()]
		if had != has || had && !old.same(now) {
			changed = append(changed, t.on())
			kinds[t.on().Kind] = true
		}
	}
	for kind := range kinds {
		rows := slices.DeleteFunc(slices.Clone(m.rows[kind]), func(row storedRow) bool { return slices.Contains(changed, row.ref()) })
		for _, ref := range changed {
			if row, has := fresh[ref]; has && ref.Kind == kind {
				at, _ := slices.BinarySearchFunc(rows, row, storedRow.compare)
				rows = slices.Insert(rows, at, row)
			}
		}
		if m.rows[kind] = rows; len(rows) == 0 {
			delete(m.rows, kind)
		}
	}
	return changed
}

// takeLinks puts the relations that were read in place of those of the touched records.
func (m *Mirror) takeLinks(touched map[domain.Ref]touch, read []storedLink) (changed []domain.Relation) {
	fresh := make(map[linkKey]storedLink, len(read))
	for _, link := range read {
		fresh[link.key()] = link
	}
	around := false
	for _, t := range touched {
		around = around || t.hasAround()
	}
	var gone []int
	for i, rel := range m.relations {
		_, hit := touched[rel.From]
		if !hit && around {
			hit = touched[rel.To].hasAround()
		}
		if !hit {
			continue
		}
		old := storedLink{made: m.made[i], rel: rel}
		if now, still := fresh[old.key()]; still && old.same(now) {
			delete(fresh, old.key())
			continue
		}
		gone = append(gone, i)
		changed = append(changed, rel)
	}
	if len(gone) == 0 && len(fresh) == 0 {
		return nil
	}
	came := make([]storedLink, 0, len(fresh))
	for _, link := range fresh {
		came = append(came, link)
	}
	slices.SortFunc(came, storedLink.compare)
	room := len(m.relations) - len(gone) + len(came)
	relations, made := make([]domain.Relation, 0, room), make([]string, 0, room)
	from := 0
	keep := func(to int) {
		relations, made = append(relations, m.relations[from:to]...), append(made, m.made[from:to]...)
	}
	for len(gone)+len(came) > 0 {
		at := len(m.relations)
		if len(came) > 0 {
			at = m.placeOf(came[0])
		}
		if len(gone) > 0 && gone[0] < at {
			keep(gone[0])
			from, gone = gone[0]+1, gone[1:]
			continue
		}
		keep(at)
		from = at
		relations, made = append(relations, came[0].relation()), append(made, came[0].madeAt())
		changed = append(changed, came[0].relation())
		came = came[1:]
	}
	keep(len(m.relations))
	m.relations, m.made = relations, made
	return changed
}

// placeOf is where a relation goes among those that the mirror has.
func (m *Mirror) placeOf(link storedLink) int {
	lo, hi := 0, len(m.relations)
	for lo < hi {
		mid := (lo + hi) / 2
		if (storedLink{made: m.made[mid], rel: m.relations[mid]}).compare(link) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (m *Mirror) find(ref domain.Ref) (storedRow, bool) {
	rows := m.rows[ref.Kind]
	i := slices.IndexFunc(rows, func(row storedRow) bool { return row.ref().ID == ref.ID })
	if i < 0 {
		return storedRow{}, false
	}
	return rows[i], true
}

// Record is a record, archived or not.
func (m *Mirror) Record(ref domain.Ref) (domain.Record, bool) {
	row, ok := m.find(ref)
	return row.record(), ok
}

// Relations are all relations, the newest first. The next Refresh gives another slice when they
// change, and leaves this one as it is.
func (m *Mirror) Relations() []domain.Relation { return m.relations }

// List is what Store.List gives. The slice is the caller's own.
func (m *Mirror) List(q domain.Query) []domain.Record {
	kinds := []string{q.Kind}
	if q.Kind == "" {
		kinds = m.kinds()
	}
	var out []domain.Record
	for _, kind := range kinds {
		for _, row := range m.rows[kind] {
			if rec := row.record(); q.MatchesFilters(rec) {
				out = append(out, rec)
			}
		}
	}
	return arrange(q, out, func(kind string) string {
		noun, _ := m.Record(domain.Ref{Kind: "noun", ID: kind})
		return noun.NounSchema().EffectiveLabelProp()
	})
}

func (m *Mirror) kinds() []string {
	out := make([]string, 0, len(m.rows))
	for kind := range m.rows {
		out = append(out, kind)
	}
	slices.Sort(out)
	return out
}

// Counts is what Store.CountByKindOptions gives.
func (m *Mirror) Counts(includeArchived bool) map[string]int {
	counts := map[string]int{}
	for kind, rows := range m.rows {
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
// from before the epoch moves until the write is done.
func (s *Store) readSince(ctx context.Context, epoch int64, sound bool) (reading, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.epoch.Load()
	if sound {
		if touched, ok := s.changes.since(epoch, now); ok && len(touched) <= mostTouched {
			rows, links, err := s.readTouchedLocked(ctx, touched)
			if err == nil {
				return reading{epoch: now, some: true, touched: touched, rows: rows, links: links}, nil
			}
		}
	}
	all := reading{epoch: now}
	var bad error // one record that can not be read does not take the others away
	err := s.eachRowLocked(ctx, `1`, nil, func(row storedRow, err error) error {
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
	err = s.eachLinkLocked(ctx, "", nil, all.addLink)
	if err != nil {
		all.dropLinks()
	}
	return all, err
}

func (s *Store) readTouchedLocked(ctx context.Context, touched map[domain.Ref]touch) (rows []storedRow, links []storedLink, err error) {
	for _, t := range sortedTouches(touched) {
		ref := t.on()
		if t.hasRecord() {
			err := s.eachRowLocked(ctx, `kind=? AND id=?`, []any{ref.Kind, ref.ID}, func(row storedRow, err error) error {
				rows = append(rows, row)
				return err
			})
			if err != nil {
				return nil, nil, err
			}
		}
		where, args := " WHERE from_kind=? AND from_id=?", []any{ref.Kind, ref.ID}
		if t.hasAround() {
			where, args = where+" OR to_kind=? AND to_id=?", append(args, ref.Kind, ref.ID)
		}
		if err := s.eachLinkLocked(ctx, where, args, func(link storedLink) { links = append(links, link) }); err != nil {
			return nil, nil, err
		}
	}
	return rows, links, nil
}
