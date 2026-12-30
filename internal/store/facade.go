package store

import (
	"context"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// The Store is its own facade. Nobody outside this package gets the database, a transaction or the
// mirror: whoever has the Store asks it, and it decides whether memory or the tables answer.
//
//   - A program that shows data opens a Window. From its first Refresh on, all records and
//     relations are in memory, once for the whole Store.
//   - Every write tells the memory what it touched, and the memory reads only that again.
//   - Get, List, Related and the like answer from memory only when it is certain that no other
//     process wrote meanwhile. To know that costs one small question to SQLite.
//   - A Window does not ask even that. It shows what this process knows, and learns of the writes
//     of others from CheckOutside. That is what a frame needs, and it reads no table.
//
// A program without a Window, such as one call of the CLI, keeps nothing and reads the tables.

// memory is the mirror of a Store with the lock that lets many read it. Who holds mu may take
// Store.mu, and never the other way round.
type memory struct {
	mu      sync.RWMutex
	data    *mirror // nil until a Window wants it, and after Close
	closed  bool
	windows []*Window
}

// read runs do with a mirror that has every write of this process. It is false when there is
// none, or when only reading everything would help: then the tables have to answer.
func (m *memory) read(ctx context.Context, do func(*mirror)) bool {
	if m.readCurrent(do) {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.catchUpLocked(ctx) {
		return false
	}
	do(m.data)
	return true
}

func (m *memory) readCurrent(do func(*mirror)) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.data == nil || !m.data.current() {
		return false
	}
	do(m.data)
	return true
}

func (m *memory) catchUpLocked(ctx context.Context) bool {
	if m.data == nil {
		return false
	}
	if m.data.current() {
		return true
	}
	changed, ok := m.data.catchUp(ctx)
	if ok {
		m.tellLocked(changed)
	}
	return ok
}

func (m *memory) tellLocked(changed Changes) {
	for _, w := range m.windows {
		w.hear(changed)
	}
}

// took is called after each write, when its lock is free again. Whoever draws next finds the
// memory up to date.
func (m *memory) took(ctx context.Context) {
	if !m.readCurrent(func(*mirror) {}) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.catchUpLocked(ctx)
	}
}

// peek runs do with the mirror as it is. It reads no table, and is false without a mirror.
func (m *memory) peek(do func(*mirror)) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.data == nil {
		return false
	}
	do(m.data)
	return true
}

// refresh brings the memory up to date for w, also when that means to read everything, and gives
// what w has not heard of yet.
func (m *memory) refresh(ctx context.Context, w *Window) (Changes, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Changes{whole: true}, ErrClosed
	}
	if m.data == nil {
		m.data = newMirror(w.of())
	}
	if !slices.Contains(m.windows, w) {
		m.windows = append(m.windows, w)
	}
	var err error
	if !m.data.current() {
		var changed Changes
		changed, err = m.data.Refresh(ctx)
		m.tellLocked(changed)
	}
	return w.show(m.data), err
}

func (m *memory) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data, m.windows, m.closed = nil, nil, true
}

// Window is what one window shows of the Store. It takes in what was written when it is refreshed;
// until then its lists stay as they are. One goroutine uses it.
//
// Its records and relations are shared with everybody else, so nobody may write to their
// properties. Whoever wants to, asks the Store, which gives away copies.
type Window struct {
	store     *Store
	news      Changes // what it has not shown yet; guarded by memory.mu
	epoch     int64
	rows      rowLists
	settings  map[string]domain.Record
	relations []domain.Relation
	checks    sideRows[MessageCheck]
	reads     map[readsOf]sideRows[domain.SourceRead]
	histories map[pastOf]past
}

// sideRows are rows of a side table, with the state of the tables that they are of.
type sideRows[T any] struct {
	known bool
	at    sideState
	list  []T
}

func (r sideRows[T]) of(at sideState) bool { return r.known && r.at == at }
func (r sideRows[T]) rows() []T            { return slices.Clone(r.list) }

// shown gives the rows that it has, or reads them again when some may be others.
func (r sideRows[T]) shown(s *Store, read func() ([]T, error)) (sideRows[T], error) {
	at, sure := s.sideNow()
	if sure && r.of(at) {
		return r, nil
	}
	list, err := read()
	return sideRows[T]{known: sure && err == nil, at: at, list: list}, err
}

type readsOf struct {
	source string
	limit  int
}

type pastOf struct {
	ref   domain.Ref
	limit int
}

// past is the history of a record, with the epoch of its last write.
type past struct {
	at   int64
	sets []domain.ChangeSet
}

func (p past) of(at int64) bool            { return p.at == at }
func (p past) changes() []domain.ChangeSet { return p.sets }

// NewWindow makes one that shows nothing yet.
func (s *Store) NewWindow() *Window { return &Window{store: s, news: Changes{whole: true}} }

func (s *Store) recollection() *memory { return &s.memory }

func (w *Window) of() *Store           { return w.store }
func (w *Window) hear(changed Changes) { w.news = w.news.and(changed) }

func (w *Window) show(m *mirror) (news Changes) {
	w.epoch, w.rows, w.settings, w.relations = m.Epoch(), m.lists(), m.settingsByID(), m.Relations()
	news, w.news = w.news, Changes{}
	return news
}

// Refresh takes in what was written since the last call, and says what that was. With an error the
// window has what could be read, and the next call reads everything again.
func (w *Window) Refresh(ctx context.Context) (Changes, error) {
	return w.store.recollection().refresh(ctx, w)
}

// Epoch is the epoch of the store that the lists are of.
func (w *Window) Epoch() int64 { return w.epoch }

// Relations are all relations, the newest first. No Refresh changes the slice that it gave before.
func (w *Window) Relations() []domain.Relation { return w.relations }

// Setting is a setting that is not archived.
func (w *Window) Setting(id string) (domain.Record, bool) {
	rec, ok := w.settings[id]
	return rec, ok
}

// Counts are the records of each noun.
func (w *Window) Counts(includeArchived bool) map[string]int { return w.rows.counts(includeArchived) }

// List is what Store.List gives for nouns whose records are in the table of records, and for a
// query without conditions. The slice is the caller's own. Query answers every query.
func (w *Window) List(q domain.Query) []domain.Record { return w.rows.list(q) }

// Record is a record that is saved, archived or not.
func (w *Window) Record(ref domain.Ref) (rec domain.Record, ok bool) {
	w.store.recollection().peek(func(m *mirror) { rec, ok = m.Record(ref) })
	return rec, ok
}

// Links are the relations that start or end at a record, the newest first.
func (w *Window) Links(ref domain.Ref) (links []domain.Relation) {
	w.store.recollection().peek(func(m *mirror) { links = m.Links(ref) })
	return links
}

// Get is Store.Get with what this process knows of. That a record is not there, it knows too.
// Only the rows of a side table are always read.
func (w *Window) Get(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	if rec, known, err := w.store.recall(ctx, ref); known {
		return rec, err
	}
	return w.store.readTables(ctx, ref)
}

// Query is Store.List with what this process knows of. Side tables, conditions and lists of sorts
// are still read.
func (w *Window) Query(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if lists, ok := w.store.recallLists(ctx, q); ok {
		return lists.list(q), nil
	}
	return w.store.queryTables(ctx, q)
}

// ConnectedGraph is Store.ConnectedGraph with what this process knows of.
func (w *Window) ConnectedGraph(ctx context.Context, ref domain.Ref, maxDepth int) (g ConnectedGraph, err error) {
	if w.store.recollection().read(ctx, func(m *mirror) { g, err = connectedGraph(recalled{ctx, w.store, m}, ref, maxDepth) }) {
		return g, err
	}
	return w.store.graphOfTables(ctx, ref, maxDepth)
}

// SavedBy is Store.SavedBy with what this process knows of.
func (w *Window) SavedBy(ctx context.Context) (string, error) { return savedBy(ctx, w.Get, w.Query) }

// OpenChecks is Store.OpenChecks. They are read again when some may be others.
func (w *Window) OpenChecks(ctx context.Context) (_ []MessageCheck, err error) {
	w.checks, err = w.checks.shown(w.store, func() ([]MessageCheck, error) { return w.store.OpenChecks(ctx) })
	return w.checks.rows(), err
}

// SourceReads is Store.SourceReads. They are read again when some may be others.
func (w *Window) SourceReads(ctx context.Context, source string, limit int) ([]domain.SourceRead, error) {
	key := readsOf{source: source, limit: limit}
	now, err := w.reads[key].shown(w.store, func() ([]domain.SourceRead, error) { return w.store.SourceReads(ctx, source, limit) })
	if w.reads == nil {
		w.reads = map[readsOf]sideRows[domain.SourceRead]{}
	}
	w.reads[key] = now
	return now.rows(), err
}

// mostHistories is how many are kept: enough for the records that a page shows at once.
const mostHistories = 64

// RecordHistory is Store.RecordHistory. It is read again when a write named the record.
func (w *Window) RecordHistory(ctx context.Context, ref domain.Ref, limit int) ([]domain.ChangeSet, error) {
	var at int64
	key := pastOf{ref: ref, limit: limit}
	known := w.store.recollection().read(ctx, func(m *mirror) { at = max(m.writtenAt(ref), m.writtenAt(m.moved(ref))) })
	if had, ok := w.histories[key]; ok && known && had.of(at) {
		return had.changes(), nil
	}
	sets, err := w.store.RecordHistory(ctx, ref, limit)
	if err != nil || !known {
		return sets, err
	}
	if w.histories == nil || len(w.histories) >= mostHistories {
		w.histories = map[pastOf]past{}
	}
	w.histories[key] = past{at: at, sets: sets}
	return sets, nil
}

// recall looks a record up in memory. known is false when memory can not tell.
func (s *Store) recall(ctx context.Context, ref domain.Ref) (rec domain.Record, known bool, err error) {
	if _, side := virtualNoun(ref.Kind); side {
		return domain.Record{}, false, nil
	}
	known = s.memory.read(ctx, func(m *mirror) { rec, err = m.look(ref) })
	return rec, known, err
}

func (s *Store) recallLists(ctx context.Context, q domain.Query) (lists rowLists, ok bool) {
	if _, side := virtualNoun(q.Kind); side || len(q.Conditions) > 0 || len(q.Sorts) > 0 {
		return nil, false
	}
	ok = s.memory.read(ctx, func(m *mirror) { lists = m.lists() })
	return lists, ok
}

// remembers is true when the memory is sure to have all that is saved, also by other processes.
// It is a promise about this moment: a write of this process after it still counts, because every
// reading of the memory looks for those.
func (s *Store) remembers(ctx context.Context) bool {
	if !s.memory.peek(func(*mirror) {}) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil || !s.outside.looked() {
		return false
	}
	var version int64
	if err := db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return false
	}
	return s.outside.sawAll(version)
}

// Get retrieves a single record by Ref, also one of a VirtualNoun. The record is the caller's own.
func (s *Store) Get(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	if s.remembers(ctx) {
		if rec, known, err := s.recall(ctx, ref); known {
			return ownRecord(rec), err
		}
	}
	return s.readTables(ctx, ref)
}

// List queries records matching optional kind, search text, property filters, and sort order. The
// records are the caller's own.
func (s *Store) List(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if s.remembers(ctx) {
		if lists, ok := s.recallLists(ctx, q); ok {
			return ownRecords(lists.list(q)), nil
		}
	}
	return s.queryTables(ctx, q)
}

// CountByKindOptions returns a map of record counts per kind, optionally including archived records.
func (s *Store) CountByKindOptions(ctx context.Context, includeArchived bool) (map[string]int, error) {
	if s.remembers(ctx) {
		if lists, ok := s.recallLists(ctx, domain.Query{}); ok {
			return lists.counts(includeArchived), nil
		}
	}
	return s.countTables(ctx, includeArchived)
}

// Related returns all outgoing and incoming relations touching ref (filtered by optional edge).
func (s *Store) Related(ctx context.Context, ref domain.Ref, edge string) (out []domain.Relation, err error) {
	if s.remembers(ctx) && s.memory.read(ctx, func(m *mirror) { out = m.Links(m.moved(ref)) }) {
		return ownRelations(out, edge), nil
	}
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	rels, err := db.related(ctx, db.moved(ctx, ref))
	if err != nil {
		return nil, err
	}
	return ownRelations(rels, edge), nil
}

// ConnectedGraph returns the hydrated 1-hop direct and optional 2-hop indirect
// relation graph around ref across all noun kinds.
func (s *Store) ConnectedGraph(ctx context.Context, ref domain.Ref, maxDepth int) (g ConnectedGraph, err error) {
	if s.remembers(ctx) && s.memory.read(ctx, func(m *mirror) { g, err = connectedGraph(recalled{ctx, s, m}, ref, maxDepth) }) {
		return g.own(), err
	}
	return s.graphOfTables(ctx, ref, maxDepth)
}

func (s *Store) readTables(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return domain.Record{}, err
	}
	defer done()
	return db.look(ctx, ref)
}

func (s *Store) graphOfTables(ctx context.Context, ref domain.Ref, maxDepth int) (ConnectedGraph, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return ConnectedGraph{}, err
	}
	defer done()
	return connectedGraph(savedAround{ctx, db}, ref, maxDepth)
}

// surroundings are the records and relations that a graph is made of.
type surroundings interface {
	look(ref domain.Ref) (domain.Record, error)
	related(ref domain.Ref) ([]domain.Relation, error)
}

// savedAround has them from the tables, all from one reading.
type savedAround struct {
	ctx context.Context
	db  tables
}

func (a savedAround) look(ref domain.Ref) (domain.Record, error) { return a.db.look(a.ctx, ref) }
func (a savedAround) related(ref domain.Ref) ([]domain.Relation, error) {
	return a.db.related(a.ctx, ref)
}

// recalled has them from memory, for a caller that holds memory.mu. Only a row of a side table is read.
type recalled struct {
	ctx   context.Context
	store *Store
	data  *mirror
}

func (r recalled) look(ref domain.Ref) (domain.Record, error) {
	if _, side := virtualNoun(ref.Kind); side {
		return r.store.readTables(r.ctx, ref)
	}
	return r.data.look(ref)
}

func (r recalled) related(ref domain.Ref) ([]domain.Relation, error) { return r.data.Links(ref), nil }

// ownRecord is a copy that shares nothing with rec, however deep.
func ownRecord(rec domain.Record) domain.Record {
	if rec.Props != nil {
		rec.Props = ownValue(rec.Props).(map[string]any)
	}
	return rec
}

func ownRecords(recs []domain.Record) []domain.Record {
	for i, rec := range recs {
		recs[i] = ownRecord(rec)
	}
	return recs
}

func ownRelations(rels []domain.Relation, edge string) (out []domain.Relation) {
	for _, rel := range rels {
		if edge != "" && rel.Edge != edge {
			continue
		}
		rel.Meta, _ = ownValue(rel.Meta).(map[string]any)
		out = append(out, rel)
	}
	return out
}

// ownValue copies a value as JSON gives it: only maps and lists can be changed in place.
func ownValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, value := range v {
			out[name] = ownValue(value)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = ownValue(value)
		}
		return out
	}
	return v
}
