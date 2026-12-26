package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"bright/internal/domain"
)

// outsideWatch tells writes of other processes from our own. Its fields are guarded by Store.mu.
type outsideWatch struct {
	version int64    // PRAGMA data_version at the last look; it moves only when another connection commits
	events  seqWatch // the history
	signals seqWatch // changes without a history row
	primed  bool
}

func (w *outsideWatch) wroteEvent(seq int64) {
	if w.primed {
		w.events.wrote(seq)
	}
}

func (w *outsideWatch) wroteSignal(seq int64) {
	if w.primed {
		w.signals.wrote(seq)
	}
}

// moved records the data version and reports whether it changed. While it stays the same
// everything written since the last look is ours, so the watch can move past it.
func (w *outsideWatch) moved(version int64) bool {
	if w.primed && w.version == version {
		w.events.passOwn()
		w.signals.passOwn()
		return false
	}
	w.version = version
	return true
}

// start begins the watch at the current end of both tables.
func (w *outsideWatch) start(event, signal int64) {
	w.primed = true
	w.events.start(event)
	w.signals.start(signal)
}

// again makes the next look read what is new also when nobody writes in between.
func (w *outsideWatch) again() { w.version = -1 }

func (w *outsideWatch) started() bool { return w.primed }

func (w *outsideWatch) since() (event, signal int64) { return w.events.since(), w.signals.since() }

func (w *outsideWatch) ownEvent(seq int64) bool { return w.events.isOwn(seq) }

func (w *outsideWatch) ownSignal(seq int64) bool { return w.signals.isOwn(seq) }

// seqWatch is a place in a table whose rows get ever higher numbers.
type seqWatch struct {
	last int64          // newest row at the last look
	own  map[int64]bool // our rows since then
}

func (w *seqWatch) start(seq int64) { w.last, w.own = seq, map[int64]bool{} }

func (w *seqWatch) wrote(seq int64) { w.own[seq] = true }

func (w *seqWatch) passOwn() {
	for seq := range w.own {
		w.last = max(w.last, seq)
	}
	clear(w.own)
}

func (w *seqWatch) since() int64 { return w.last }

func (w *seqWatch) isOwn(seq int64) bool { return w.own[seq] }

// maxOutsideEvents is how many outside events are passed on one by one; the rest count as one.
const maxOutsideEvents = 500

// CheckOutside looks for writes by other processes since the last call. When there are any it
// moves the epoch once and tells subscribers which records changed (events without a payload).
// With nothing new it costs one PRAGMA. The first call starts the watch: it reports nothing, but
// moves the epoch, for who read the store before.
func (s *Store) CheckOutside(ctx context.Context) (bool, error) {
	events, fresh, err := s.outsideEvents(ctx)
	if err != nil || !fresh {
		return false, err
	}
	for _, ev := range events {
		s.notify(ev)
	}
	return true, nil
}

// outsideEvents are the writes of others since the last look. When there are any, fresh is true
// and the epoch has moved, with the names of what they touched as far as those are known.
func (s *Store) outsideEvents(ctx context.Context) (events []domain.Event, fresh bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, false, err
	}
	var version, lastEvent, lastSignal int64
	if err := db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return nil, false, err
	}
	if !s.outside.moved(version) {
		return nil, false, nil
	}
	defer func() {
		if err != nil {
			s.outside.again()
		}
	}()
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(seq), 0) FROM events), (SELECT COALESCE(MAX(seq), 0) FROM record_signals)`).Scan(&lastEvent, &lastSignal); err != nil {
		return nil, false, err
	}
	if !s.outside.started() {
		s.outside.start(lastEvent, lastSignal)
		s.moveEpochBlindLocked() // nobody watched until now
		return nil, false, nil
	}
	sinceEvent, sinceSignal := s.outside.since()
	history, err := newRows(ctx, db, `SELECT seq, kind, ref_kind, ref_id,
			kind='record.updated' AND (json_extract(payload_json,'$.before.id') IS NOT ref_id OR json_extract(payload_json,'$.before.kind') IS NOT ref_kind)
		FROM events WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceEvent, lastEvent, s.outside.ownEvent)
	if err != nil {
		return nil, false, err
	}
	quiet, err := newRows(ctx, db, `SELECT seq, 'record.updated', ref_kind, ref_id, 0 FROM record_signals WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceSignal, lastSignal, s.outside.ownSignal)
	if err != nil {
		return nil, false, err
	}
	s.outside.start(lastEvent, lastSignal)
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
		signals[i].Seq = 0 // the number of a signal is not one of the history
	}
	return append(history.list(), signals...), true, nil
}

// outsideRows are writes of others, oldest first, and what they touched.
type outsideRows struct {
	events  []domain.Event
	touches []touch
	blind   bool // there is more than the touches say
}

// take is false when there is no room for one more.
func (r *outsideRows) take(ev domain.Event, renamed bool) bool {
	if len(r.touches) >= maxOutsideEvents {
		r.blind = true
		return false
	}
	t, known := outsideTouch(ev, renamed)
	r.touches = append(r.touches, t)
	r.blind = r.blind || !known
	if ev.Ref != anyRecord {
		r.events = append(r.events, ev)
	}
	return true
}

func (r *outsideRows) none() bool           { return len(r.touches) == 0 }
func (r *outsideRows) list() []domain.Event { return r.events }

func (r *outsideRows) and(other *outsideRows) (touches []touch, known bool) {
	return append(slices.Clone(r.touches), other.touches...), !r.blind && !other.blind
}

// newRows are the rows of others.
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
		if err := rows.Scan(&ev.Seq, &ev.Kind, &ev.Ref.Kind, &ev.Ref.ID, &renamed); err != nil {
			return nil, err
		}
		if !own(ev.Seq) && !out.take(ev, renamed) {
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
