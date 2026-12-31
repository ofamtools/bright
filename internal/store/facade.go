package store

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// The Store is its own facade. Nobody outside this package gets the database, a transaction or the
// mirror: whoever has the Store asks it, and it decides whether memory or the tables answer.
//
//   - A program that shows data opens a Window. From its first Refresh on, all records and
//     relations are in memory, once for the whole Store.
//     Records of some nouns, and archived ones, come in only when somebody asks a window for them
//     (window_cold.go). Until then the tables answer for them, and a frame goes on without them.
//   - Every write says what it touched. The Refresher reads only that again, in the background, and
//     publishes the next Snapshot. A write is done when that is out, so whoever wrote finds it.
//   - Who reads a Snapshot takes one pointer. No lock is held, and no write is waited for.
//   - Write saves in the background. The windows show the change at once: what they get is the saved
//     Snapshot with the open writes laid over it (shown_view.go), as one more Snapshot. So lists,
//     counts and versions have it, and nobody who reads or draws has to know of open writes.
//   - Get, List, Related and the like answer from memory only when it is certain that no other
//     process wrote meanwhile. To know that costs one small question to SQLite.
//   - A Window does not ask even that. It shows what this process knows, and learns of the writes
//     of others from CheckOutside. That is what a frame needs, and it reads no table.
//   - The rows of side tables that a window shows, and the past that it asked for, are renewed
//     before the next Snapshot is published (side_view.go).
//
// Store.Get and its like give what is saved, also to whoever checks before a write. What the owner
// sees, open writes included, is what a Window and Latest give.
//
// Nobody has to say what is out of date: Snapshot.Version tells of each noun whether it changed.
// A program without a Window, such as one call of the CLI, keeps nothing and reads the tables.

// memory is the newest Snapshot of a Store and the Refresher that makes the next one.
type memory struct {
	saved atomic.Pointer[Snapshot]  // nil until a Window wants it, and after Close
	view  shownView                 // what the windows show: saved, and the open writes
	side  sideView                  // and what is in no snapshot
	work  atomic.Pointer[Refresher] // the same
	mu    sync.Mutex                // guards closed, and that only one Refresher starts
	over  bool

	hearMu sync.RWMutex
	heard  map[int]func()
	nextID int
}

// latest is the newest snapshot of what is saved, or nil.
func (m *memory) latest() *Snapshot { return m.saved.Load() }

// shown is the newest snapshot for a window, or nil.
func (m *memory) shown() *Snapshot { return m.view.latest() }

// begin shows a write that is not saved yet.
func (m *memory) begin(change optimistic.Change, now time.Time) optimistic.Request {
	defer m.say()
	return m.view.begin(change, now)
}

// amend shows a later change in the place of one that still waits.
func (m *memory) amend(id optimistic.OpID, later optimistic.Change, now time.Time) (optimistic.Request, bool) {
	defer m.say()
	return m.view.amend(id, later, now)
}

func (m *memory) retry(id optimistic.OpID, saved func(domain.Ref) (domain.Record, bool), now time.Time) (optimistic.Request, bool) {
	defer m.say()
	return m.view.retry(id, saved, now)
}

func (m *memory) settle(r optimistic.Receipt) {
	defer m.say()
	m.view.settle(r)
}

func (m *memory) dismiss(id optimistic.OpID) {
	defer m.say()
	m.view.dismiss(id)
}
func (m *memory) writes() []optimistic.PendingOp { return m.view.list() }
func (m *memory) drawn()                         { m.view.drawn() }

func (m *memory) renewSide(ctx context.Context, s *Store, now *Snapshot) { m.side.renew(ctx, s, now) }
func (m *memory) openChecks() ([]MessageCheck, bool)                     { return m.side.openChecks() }
func (m *memory) sourceReads(source string, limit int) ([]domain.SourceRead, bool) {
	return m.side.sourceReads(source, limit)
}
func (m *memory) past(of pastOf, at int64) (past, bool) { return m.side.past(of, at) }
func (m *memory) keepPast(of pastOf, p past)            { m.side.keep(of, p) }

// nudge is for whoever moves the epoch.
func (m *memory) nudge() {
	if work := m.work.Load(); work != nil {
		work.nudge()
	}
}

// open starts the Refresher when there is none yet.
func (m *memory) open(s *Store) (*Refresher, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.over {
		return nil, ErrClosed
	}
	if m.work.Load() == nil {
		m.work.Store(startRefresher(s, m.publish))
	}
	return m.work.Load(), nil
}

func (m *memory) publish(next *Snapshot) {
	m.saved.Store(next)
	m.view.take(next)
	m.say()
}

// say tells those who listen that a window has something new to show.
func (m *memory) say() {
	m.hearMu.RLock()
	defer m.hearMu.RUnlock()
	for _, fn := range m.heard {
		fn()
	}
}

func (m *memory) hear(fn func()) (stop func()) {
	m.hearMu.Lock()
	defer m.hearMu.Unlock()
	if m.heard == nil {
		m.heard = map[int]func(){}
	}
	id := m.nextID
	m.nextID++
	m.heard[id] = fn
	return func() {
		m.hearMu.Lock()
		defer m.hearMu.Unlock()
		delete(m.heard, id)
	}
}

// current is a snapshot with every write of this process up to this epoch. It is nil when there is
// none, or when only reading everything would help: then the tables have to answer.
func (m *memory) current(ctx context.Context, epoch int64) *Snapshot {
	now, work := m.latest(), m.work.Load()
	switch {
	case now == nil || work == nil || !now.whole():
		return nil
	case now.has(epoch):
		return now
	case work.ask(ctx, false) != nil:
		return nil
	}
	if now = m.latest(); now == nil || !now.whole() {
		return nil
	}
	return now
}

// took is called after each write, when its lock is free again. It waits until the write is
// published, so that whoever draws next only takes the pointer. After a mistake every write has
// everything read again, and nobody waits for that.
func (m *memory) took(ctx context.Context, epoch int64) {
	now, work := m.latest(), m.work.Load()
	if work != nil && (now == nil || !now.has(epoch)) {
		_ = work.ask(ctx, now != nil && now.whole())
	}
}

func (m *memory) close() {
	m.mu.Lock()
	m.over = true
	work := m.work.Swap(nil)
	m.mu.Unlock()
	if work != nil {
		work.stop()
	}
	m.saved.Store(nil)
	m.view.close()
}

// Latest is the newest snapshot, with the open writes. Before the first Window, and after Close, it
// is an empty one.
func (s *Store) Latest() *Snapshot {
	if now := s.memory.shown(); now != nil {
		return now
	}
	return noSnapshot
}

// Version is Snapshot.Version of the newest snapshot.
func (s *Store) Version(kinds ...string) int64 { return s.Latest().Version(kinds...) }

// OnSnapshot has fn called whenever a snapshot was published, also for a write that no Subscribe
// hears of. fn must be quick and must not write, because the next snapshot waits for it.
func (s *Store) OnSnapshot(fn func()) (stop func()) { return s.memory.hear(fn) }

// refresher starts one when there is none yet.
func (s *Store) refresher() (*Refresher, error) { return s.memory.open(s) }

// amend puts a later change in the place of an open write that waits.
func (s *Store) amend(id optimistic.OpID, later optimistic.Change, now time.Time) (optimistic.Request, bool) {
	return s.memory.amend(id, later, now)
}

// published waits until everything that this process wrote so far is in the newest snapshot.
func (s *Store) published(ctx context.Context) { s.memory.took(ctx, s.Epoch()) }

// Window is what one window shows of the Store. It takes in what was written when it is refreshed;
// until then its lists stay as they are. One goroutine uses it.
//
// Its records and relations are shared with everybody else, so nobody may write to their
// properties. Whoever wants to, asks the Store, which gives away copies.
type Window struct {
	store  *Store
	shown  *Snapshot
	pinned bool // point lookups follow the displayed lists on a projection worker
}

// NewWindow makes one that shows nothing yet.
func (s *Store) NewWindow() *Window { return &Window{store: s, shown: noSnapshot} }

// Refresh takes in what was written until now, and says what is another since the last call. It
// waits for the Refresher when that is not done. With an error the window has what could be read,
// and the next call reads everything again.
func (w *Window) Refresh(ctx context.Context) (Changes, error) {
	work, err := w.store.refresher()
	if err != nil {
		return Changes{whole: true}, err
	}
	if !w.store.Latest().has(w.store.Epoch()) {
		err = work.ask(ctx, true)
	}
	return w.take(w.store.Latest()), err
}

// Show takes in what is published, and says what is another since the last call. It waits for
// nothing: a write that is not published yet is for the next frame. Only the first call is Refresh.
func (w *Window) Show(ctx context.Context) (Changes, error) {
	if w.shown == noSnapshot {
		return w.Refresh(ctx)
	}
	return w.take(w.store.Latest()), w.shown.Err()
}

// Sync waits until the published Snapshot reflects every write up to the current store epoch,
// without advancing this Window's shown cursor.
func (w *Window) Sync(ctx context.Context) error {
	work, err := w.store.refresher()
	if err != nil {
		return err
	}
	if !w.store.Latest().has(w.store.Epoch()) {
		return work.ask(ctx, true)
	}
	return nil
}

// Open waits until there is a snapshot at all, and shows nothing new by itself.
func (w *Window) Open(ctx context.Context) error {
	if w.Latest() != noSnapshot {
		return nil
	}
	work, err := w.store.refresher()
	if err != nil {
		return err
	}
	return work.ask(ctx, true)
}

// UpToDate is true when Show has nothing to take in.
func (w *Window) UpToDate() bool {
	now := w.Latest()
	return now == noSnapshot || now == w.shown
}

func (w *Window) take(now *Snapshot) Changes {
	if now == noSnapshot { // closed, or never read
		return Changes{whole: true}
	}
	news := now.since(w.shown)
	w.shown = now
	return news
}

// Epoch is the epoch of the store that the lists are of.
func (w *Window) Epoch() int64 { return w.shown.Epoch() }

// Number is Snapshot.Number of what the lists are of.
func (w *Window) Number() int64 { return w.shown.Number() }

// Version is Snapshot.Version of what the lists are of.
func (w *Window) Version(kinds ...string) int64 { return w.shown.Version(kinds...) }

// Relations are all relations, the newest first. No Refresh changes the slice that it gave before.
func (w *Window) Relations() []domain.Relation { return w.shown.Relations() }

// Setting is a setting that is not archived.
func (w *Window) Setting(id string) (domain.Record, bool) { return w.shown.Setting(id) }

// Counts are the records of each noun.
func (w *Window) Counts(includeArchived bool) map[string]int { return w.shown.Counts(includeArchived) }

// List is Snapshot.List. Query answers every query.
func (w *Window) List(q domain.Query) []domain.Record { return w.shown.List(q) }

// ShownActive returns a warm non-archived record from the shown snapshot without triggering cold loads.
func (w *Window) ShownActive(ref domain.Ref) (domain.Record, bool) { return w.shown.PeekActive(ref) }

// ShownActiveOf returns warm non-archived records of kind from the shown snapshot without triggering cold loads.
func (w *Window) ShownActiveOf(kind string, keep func(domain.Record) bool) []domain.Record {
	return w.shown.ActiveOf(kind, keep)
}

// ForEachShownActive visits warm non-archived records of kind in the shown snapshot without allocating.
func (w *Window) ForEachShownActive(kind string, fn func(domain.Record)) {
	w.shown.ForEachActive(kind, fn)
}

// MarkedCount returns the number of warm non-archived marked records in the shown snapshot.
func (w *Window) MarkedCount() int { return w.shown.MarkedCount() }

// Projection gives a worker its own window on the displayed snapshot. In this
// window a single-record read and the lists always see the same publication.
func (w *Window) Projection() *Window {
	return &Window{store: w.store, shown: w.shown, pinned: true}
}

// Latest is the newest snapshot available to this window.
func (w *Window) Latest() *Snapshot {
	if w.pinned {
		return w.shown
	}
	return w.store.Latest()
}

// Record is a record as the owner sees it, archived or not.
func (w *Window) Record(ref domain.Ref) (domain.Record, bool) { return w.Latest().Record(ref) }

// Links are the relations that start or end at a record, the newest first.
func (w *Window) Links(ref domain.Ref) []domain.Relation { return w.Latest().Links(ref) }

// Get is Store.Get with what this process knows of. That a record is not there, it knows too. For
// one that is not read yet it gives ErrStillReading and has it read in the background. Only the rows
// of a side table are always read.
func (w *Window) Get(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	if _, side := virtualNoun(ref.Kind); !side {
		if now := w.Latest(); now.whole() {
			return now.find(ref)
		}
	}
	return w.store.readTables(ctx, ref)
}

// Query is Store.List with what this process knows of. Side tables, conditions and lists of sorts
// are still read.
func (w *Window) Query(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if now := w.Latest(); now.whole() && listsAnswer(q) {
		return now.List(q), nil
	}
	return w.store.queryTables(ctx, q)
}

// ConnectedGraph is Store.ConnectedGraph with what this process knows of.
func (w *Window) ConnectedGraph(ctx context.Context, ref domain.Ref, maxDepth int) (ConnectedGraph, error) {
	if now := w.Latest(); now.whole() {
		return connectedGraph(recalled{ctx, w.store, now, now.askFor}, ref, maxDepth)
	}
	return w.store.graphOfTables(ctx, ref, maxDepth)
}

// SavedBy is Store.SavedBy with what this process knows of.
func (w *Window) SavedBy(ctx context.Context) (string, error) { return savedBy(ctx, w.Get, w.Query) }

// OpenChecks is Store.OpenChecks with what this process knows of.
func (w *Window) OpenChecks(ctx context.Context) ([]MessageCheck, error) {
	if checks, known := w.store.knownChecks(); known {
		return checks, nil
	}
	return w.store.OpenChecks(ctx)
}

// SourceReads is Store.SourceReads with what this process knows of.
func (w *Window) SourceReads(ctx context.Context, source string, limit int) ([]domain.SourceRead, error) {
	if reads, known := w.store.knownReads(source, limit); known {
		return reads, nil
	}
	return w.store.SourceReads(ctx, source, limit)
}

// RecordHistory is Store.RecordHistory. The first look at a record reads the table; after that the
// history is renewed with each write that names the record.
func (w *Window) RecordHistory(ctx context.Context, ref domain.Ref, limit int) ([]domain.ChangeSet, error) {
	p, err := w.past(ctx, pastOf{ref: ref, limit: limit})
	return p.changes(), err
}

// EverLinked is Store.EverLinked, kept in the same way.
func (w *Window) EverLinked(ctx context.Context, from domain.Ref, edge string) (bool, error) {
	p, err := w.past(ctx, pastOf{ref: from, edge: edge})
	return p.everLinked(), err
}

func (w *Window) past(ctx context.Context, of pastOf) (past, error) {
	now := w.Latest()
	if !now.whole() {
		return of.read(ctx, w.store, 0)
	}
	return w.store.pastAt(ctx, of, of.writtenAt(now))
}

// recall is a snapshot with all that is saved, also by other processes, or nil when the tables have
// to answer.
func (s *Store) recall(ctx context.Context) *Snapshot {
	if !s.remembers(ctx) {
		return nil
	}
	return s.memory.current(ctx, s.Epoch())
}

// listsAnswer is true for a query that the lists in memory can answer.
func listsAnswer(q domain.Query) bool {
	_, side := virtualNoun(q.Kind)
	return !side && len(q.Conditions) == 0 && len(q.Sorts) == 0
}

// remembers is true when the memory is sure to have all that is saved, also by other processes.
// It is a promise about this moment: a write of this process after it still counts, because every
// reading of the memory looks for those.
func (s *Store) remembers(ctx context.Context) bool {
	if s.memory.latest() == nil {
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
	if _, side := virtualNoun(ref.Kind); !side {
		if now := s.recall(ctx); now != nil {
			if rec, err := now.look(ref); err != ErrStillReading {
				return ownRecord(rec), err
			}
		}
	}
	return s.readTables(ctx, ref)
}

// List queries records matching optional kind, search text, property filters, and sort order. The
// records are the caller's own.
func (s *Store) List(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if listsAnswer(q) {
		if now := s.recall(ctx); now != nil && now.answers(q) {
			return ownRecords(now.List(q)), nil
		}
	}
	return s.queryTables(ctx, q)
}

// CountByKindOptions returns a map of record counts per kind, optionally including archived records.
func (s *Store) CountByKindOptions(ctx context.Context, includeArchived bool) (map[string]int, error) {
	if now := s.recall(ctx); now != nil {
		return now.Counts(includeArchived), nil
	}
	return s.countTables(ctx, includeArchived)
}

// Related returns all outgoing and incoming relations touching ref (filtered by optional edge).
func (s *Store) Related(ctx context.Context, ref domain.Ref, edge string) ([]domain.Relation, error) {
	if now := s.recall(ctx); now != nil && now.linksKnown(now.follow(ref)) {
		return ownRelations(now.Links(now.follow(ref)), edge), nil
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
func (s *Store) ConnectedGraph(ctx context.Context, ref domain.Ref, maxDepth int) (ConnectedGraph, error) {
	if now := s.recall(ctx); now != nil {
		whole := true
		g, err := connectedGraph(recalled{ctx, s, now, func(domain.Ref) { whole = false }}, ref, maxDepth)
		if whole {
			return g.own(), err
		}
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

// recalled has them from one snapshot. Only a row of a side table is read. missed gets the records
// that the snapshot has not read yet, or not all relations of.
type recalled struct {
	ctx   context.Context
	store *Store
	data  *Snapshot

	missed func(domain.Ref)
}

func (r recalled) look(ref domain.Ref) (domain.Record, error) {
	if _, side := virtualNoun(ref.Kind); side {
		return r.store.readTables(r.ctx, ref)
	}
	rec, err := r.data.look(ref)
	if err == ErrStillReading {
		r.missed(ref)
	}
	return rec, err
}

func (r recalled) related(ref domain.Ref) ([]domain.Relation, error) {
	if !r.data.linksKnown(ref) {
		r.missed(ref)
	}
	return r.data.linksOf(ref), nil
}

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
