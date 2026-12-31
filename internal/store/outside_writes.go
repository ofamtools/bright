package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// outsideWatch tells writes of other processes from our own. All fields except checkMu and noting are guarded by Store.mu.
type outsideWatch struct {
	checkMu sync.Mutex // serializes CheckOutside without holding Store.mu across SQLite I/O
	version int64      // PRAGMA data_version at the last look; moves only when another connection commits
	events  seqWatch
	signals seqWatch
	staged  stagedRows
	noting  atomic.Bool // own rows are kept from before the first look reads, so that it misses none
	primed  bool
}

func (w *outsideWatch) lock()                             { w.checkMu.Lock(); w.noting.Store(true) }
func (w *outsideWatch) unlock()                           { w.checkMu.Unlock() }
func (w *outsideWatch) isNoting() bool                    { return w.noting.Load() }
func (w *outsideWatch) stageEvent(tx *sql.Tx, seq int64)  { w.stagedFor(tx).addEvent(seq) }
func (w *outsideWatch) stageSignal(tx *sql.Tx, seq int64) { w.stagedFor(tx).addSignal(seq) }

// stagedFor is what this transaction wrote; anything of another transaction was rolled back.
func (w *outsideWatch) stagedFor(tx *sql.Tx) *stagedRows {
	if !w.staged.of(tx) {
		w.staged = stagedRows{tx: tx}
	}
	return &w.staged
}

// finish ends a transaction. Only saved rows are ours; rolled-back numbers may go to another process.
func (w *outsideWatch) finish(tx *sql.Tx, saved bool) {
	if saved && w.noting.Load() && w.staged.of(tx) {
		w.events.wrote(w.staged.eventRows()...)
		w.signals.wrote(w.staged.signalRows()...)
	}
	w.staged = stagedRows{}
}

type stagedRows struct {
	tx              *sql.Tx
	events, signals []int64
}

// stagedMark is how much of a transaction is written, for a savepoint in it.
type stagedMark struct{ events, signals int }

func (w *outsideWatch) mark(tx *sql.Tx) stagedMark { return w.stagedFor(tx).mark() }

// backTo forgets what was written since: those numbers go to whoever writes next.
func (w *outsideWatch) backTo(tx *sql.Tx, m stagedMark) { w.stagedFor(tx).backTo(m) }

func (m stagedMark) of(events, signals []int64) ([]int64, []int64) {
	return events[:m.events], signals[:m.signals]
}
func (r *stagedRows) mark() stagedMark {
	return stagedMark{events: len(r.events), signals: len(r.signals)}
}
func (r *stagedRows) backTo(m stagedMark) { r.events, r.signals = m.of(r.events, r.signals) }
func (r *stagedRows) of(tx *sql.Tx) bool  { return r.tx == tx }
func (r *stagedRows) addEvent(seq int64)  { r.events = append(r.events, seq) }
func (r *stagedRows) addSignal(seq int64) { r.signals = append(r.signals, seq) }
func (r *stagedRows) eventRows() []int64  { return r.events }
func (r *stagedRows) signalRows() []int64 { return r.signals }

func (s *Store) commitLocked(tx *sql.Tx) error {
	err := tx.Commit()
	s.outside.finish(tx, err == nil)
	return err
}

func (w *outsideWatch) peek(version int64) (primed, same bool, evOwn, sigOwn int64) {
	return w.primed, w.primed && w.version == version, w.events.maxOwn(), w.signals.maxOwn()
}

// sawAll is true when no other connection committed after the last look.
func (w *outsideWatch) sawAll(version int64) bool { return w.looked() && w.version == version }
func (w *outsideWatch) looked() bool              { return w.primed }
func (w *outsideWatch) seen() int64               { return w.version }

func (w *outsideWatch) passOwnUpTo(evLimit, sigLimit int64) {
	w.events.advance(evLimit)
	w.signals.advance(sigLimit)
}
func (w *outsideWatch) advance(version, event, signal int64) {
	w.primed, w.version = true, version
	w.events.advance(event)
	w.signals.advance(signal)
}
func (w *outsideWatch) since() (event, signal int64) { return w.events.since(), w.signals.since() }
func (w *outsideWatch) ownEvent(seq int64) bool      { return w.events.isOwn(seq) }
func (w *outsideWatch) ownSignal(seq int64) bool     { return w.signals.isOwn(seq) }

type seqWatch struct {
	last int64
	own  map[int64]bool
}

func (w *seqWatch) wrote(seqs ...int64) {
	if w.own == nil {
		w.own = map[int64]bool{}
	}
	for _, seq := range seqs {
		w.own[seq] = true
	}
}

func (w *seqWatch) maxOwn() int64 {
	var hi int64
	for seq := range w.own {
		hi = max(hi, seq)
	}
	return hi
}

func (w *seqWatch) advance(seq int64) {
	w.last = max(w.last, seq)
	for s := range w.own {
		if s <= seq {
			delete(w.own, s)
		}
	}
}

func (w *seqWatch) since() int64         { return w.last }
func (w *seqWatch) isOwn(seq int64) bool { return w.own[seq] }

const maxOutsideEvents = 500

// CheckOutside looks for writes by other processes since the last call, moving the epoch and
// notifying subscribers without holding Store.mu exclusively across SQLite queries.
func (s *Store) CheckOutside(ctx context.Context) (bool, error) {
	events, fresh, err := s.outsideEvents(ctx)
	if err != nil {
		return false, err
	}
	if !fresh {
		s.sideWritten(ctx) // that has no event
		return false, nil
	}
	if len(events) == 0 {
		s.published(ctx)
	}
	for _, ev := range events {
		s.notify(ev)
	}
	return true, nil
}

func (s *Store) readOutside(ctx context.Context) (primed, same bool, version, lastEvent, lastSignal, evOwn, sigOwn int64, history, quiet *outsideRows, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return
	}
	if err = db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return
	}
	primed, same, evOwn, sigOwn = s.outside.peek(version)
	if same {
		return
	}
	if err = db.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(seq), 0) FROM events), (SELECT COALESCE(MAX(seq), 0) FROM record_signals)`).Scan(&lastEvent, &lastSignal); err != nil || !primed {
		return
	}
	sinceEvent, sinceSignal := s.outside.since()
	history, err = newRows(ctx, db, `SELECT seq, kind, ref_kind, ref_id,
			kind='record.updated' AND (json_extract(payload_json,'$.before.id') IS NOT ref_id OR json_extract(payload_json,'$.before.kind') IS NOT ref_kind),
			CASE WHEN kind IN ('record.updated','record.undone','record.redone') THEN COALESCE(json_extract(payload_json,'$.`+touchedKey+`'), '') ELSE '' END
		FROM events WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceEvent, lastEvent, s.outside.ownEvent)
	if err == nil {
		quiet, err = newRows(ctx, db, `SELECT seq, 'record.updated', ref_kind, ref_id, 0, '' FROM record_signals WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceSignal, lastSignal, s.outside.ownSignal)
	}
	return
}

func (s *Store) outsideEvents(ctx context.Context) ([]domain.Event, bool, error) {
	s.outside.lock()
	defer s.outside.unlock()

	primed, same, version, lastEvent, lastSignal, evOwn, sigOwn, history, quiet, err := s.readOutside(ctx)
	if err != nil {
		return nil, false, err
	}
	if same {
		if evOwn > 0 || sigOwn > 0 {
			s.mu.Lock()
			s.outside.passOwnUpTo(evOwn, sigOwn)
			s.mu.Unlock()
		}
		return nil, false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.openDBLocked(); err != nil {
		return nil, false, err
	}
	s.outside.advance(version, lastEvent, lastSignal)
	if !primed {
		s.moveEpochBlindLocked()
		return nil, false, nil
	}
	if history.none() && quiet.none() {
		return nil, false, nil
	}
	if touches, known := history.and(quiet); known {
		s.moveEpochLocked(touches...)
	} else {
		s.moveEpochBlindLocked()
	}
	signals := quiet.list()
	for i := range signals {
		signals[i].Seq = 0
	}
	return append(history.list(), signals...), true, nil
}

type outsideRows struct {
	events  []domain.Event
	touches []touch
	taken   int
	blind   bool
}

func (r *outsideRows) take(ev domain.Event, renamed bool, logged string) bool {
	if r.taken++; r.taken > maxOutsideEvents {
		r.blind = true
		return false
	}
	touches, known := outsideTouches(ev, renamed, logged)
	r.touches = append(r.touches, touches...)
	r.blind = r.blind || !known
	if ev.Ref != anyRecord {
		r.events = append(r.events, ev)
	}
	return true
}

func (r *outsideRows) none() bool           { return r.taken == 0 }
func (r *outsideRows) list() []domain.Event { return r.events }
func (r *outsideRows) and(other *outsideRows) ([]touch, bool) {
	return append(slices.Clone(r.touches), other.touches...), !r.blind && !other.blind
}

func newRows(ctx context.Context, db *sql.DB, query string, since, last int64, own func(int64) bool) (*outsideRows, error) {
	rows, err := db.QueryContext(ctx, query, since, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &outsideRows{}
	for rows.Next() {
		var ev domain.Event
		var renamed bool
		var logged string
		if err := rows.Scan(&ev.Seq, &ev.Kind, &ev.Ref.Kind, &ev.Ref.ID, &renamed, &logged); err != nil {
			return nil, err
		}
		if !own(ev.Seq) && !out.take(ev, renamed, logged) {
			break
		}
	}
	slices.Reverse(out.events)
	return out, rows.Err()
}

// WatchOutside calls CheckOutside until ctx ends or the store closes.
func (s *Store) WatchOutside(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if _, err := s.CheckOutside(ctx); errors.Is(err, ErrClosed) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
