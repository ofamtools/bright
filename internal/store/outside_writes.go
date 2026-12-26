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
// With nothing new it costs one PRAGMA. The first call only starts the watch.
func (s *Store) CheckOutside(ctx context.Context) (bool, error) {
	events, err := s.outsideEvents(ctx)
	if err != nil || len(events) == 0 {
		return false, err
	}
	s.epoch.Add(1)
	for _, ev := range events {
		s.notify(ev)
	}
	return true, nil
}

func (s *Store) outsideEvents(ctx context.Context) ([]domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	var version, lastEvent, lastSignal int64
	if err := db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return nil, err
	}
	if !s.outside.moved(version) {
		return nil, nil
	}
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(seq), 0) FROM events), (SELECT COALESCE(MAX(seq), 0) FROM record_signals)`).Scan(&lastEvent, &lastSignal); err != nil {
		return nil, err
	}
	if !s.outside.started() {
		s.outside.start(lastEvent, lastSignal)
		return nil, nil
	}
	sinceEvent, sinceSignal := s.outside.since()
	out, err := newRows(ctx, db, `SELECT seq, kind, ref_kind, ref_id FROM events WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceEvent, lastEvent, s.outside.ownEvent)
	if err != nil {
		return nil, err
	}
	quiet, err := newRows(ctx, db, `SELECT seq, 'record.updated', ref_kind, ref_id FROM record_signals WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, sinceSignal, lastSignal, s.outside.ownSignal)
	if err != nil {
		return nil, err
	}
	for i := range quiet {
		quiet[i].Seq = 0 // the number of a signal is not one of the history
	}
	s.outside.start(lastEvent, lastSignal)
	return append(out, quiet...), nil
}

// newRows are the rows of others, oldest first.
func newRows(ctx context.Context, db *sql.DB, query string, since, last int64, own func(int64) bool) ([]domain.Event, error) {
	rows, err := db.QueryContext(ctx, query, since, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Event
	for rows.Next() {
		var ev domain.Event
		if err := rows.Scan(&ev.Seq, &ev.Kind, &ev.Ref.Kind, &ev.Ref.ID); err != nil {
			return nil, err
		}
		if !own(ev.Seq) && len(out) < maxOutsideEvents {
			out = append(out, ev)
		}
	}
	slices.Reverse(out)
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
