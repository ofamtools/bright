package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"bright/internal/domain"
)

// outsideWatch tells writes of other processes from our own. Its fields are guarded by Store.mu.
type outsideWatch struct {
	version int64          // PRAGMA data_version at the last look; it moves only when another connection commits
	lastSeq int64          // newest ledger event at the last look
	own     map[int64]bool // our events since then
	primed  bool
}

func (w *outsideWatch) wrote(seq int64) {
	if w.primed {
		w.own[seq] = true
	}
}

// moved records the data version and reports whether it changed. While it stays the same
// every event since the last look is ours, so the watch can move past them.
func (w *outsideWatch) moved(version int64) bool {
	if w.primed && w.version == version {
		for seq := range w.own {
			w.lastSeq = max(w.lastSeq, seq)
		}
		clear(w.own)
		return false
	}
	w.version = version
	return true
}

// start begins the watch at the current end of the ledger.
func (w *outsideWatch) start(seq int64) { w.primed, w.lastSeq, w.own = true, seq, map[int64]bool{} }

func (w *outsideWatch) started() bool { return w.primed }

func (w *outsideWatch) since() int64 { return w.lastSeq }

func (w *outsideWatch) isOwn(seq int64) bool { return w.own[seq] }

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
	var version, last int64
	if err := db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return nil, err
	}
	if !s.outside.moved(version) {
		return nil, nil
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&last); err != nil {
		return nil, err
	}
	if !s.outside.started() {
		s.outside.start(last)
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT seq, kind, ref_kind, ref_id FROM events WHERE seq > ? AND seq <= ? ORDER BY seq DESC`, s.outside.since(), last)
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
		if !s.outside.isOwn(ev.Seq) && len(out) < maxOutsideEvents {
			out = append(out, ev)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.outside.start(last)
	slices.Reverse(out)
	return out, nil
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
