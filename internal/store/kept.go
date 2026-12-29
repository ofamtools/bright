package store

import (
	"context"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// Kept has all records of a kind, for somebody who asks for them again and again: it reads only those
// that changed since the last time. Runs grow to thousands, and each has the logs of its steps.
type Kept struct {
	store *Store
	kind  string

	mu    sync.Mutex
	byRow map[int64]keptRecord
}

type keptRecord struct {
	changed string // as it stands in the table
	rec     domain.Record
}

func (k keptRecord) record() domain.Record    { return k.rec }
func (k keptRecord) isOf(changed string) bool { return k.changed == changed }

// Keep makes one that has read nothing yet.
func (s *Store) Keep(kind string) *Kept {
	return &Kept{store: s, kind: kind, byRow: map[int64]keptRecord{}}
}

// All are the records as they are now, archived ones too, in no order. They are only to be read: the
// next call gives the same ones again.
func (k *Kept) All(ctx context.Context) ([]domain.Record, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now, err := k.store.readChanged(ctx, k.kind, k.byRow)
	if err != nil {
		return nil, err
	}
	k.byRow = now
	out := make([]domain.Record, 0, len(now))
	for _, one := range now {
		out = append(out, one.record())
	}
	return out, nil
}

// readChanged is what a kind has now, by the row in the table. When each was changed stands in an
// index, so that nothing else of an old one is read.
func (s *Store) readChanged(ctx context.Context, kind string, known map[int64]keptRecord) (map[int64]keptRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	now, other, err := func() (map[int64]keptRecord, []int64, error) {
		rows, err := db.QueryContext(ctx, `SELECT rowid, updated_at FROM records WHERE kind=?`, kind)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		now, other := make(map[int64]keptRecord, len(known)), []int64(nil)
		for rows.Next() {
			var row int64
			var changed string
			if err := rows.Scan(&row, &changed); err != nil {
				return nil, nil, err
			}
			if had, ok := known[row]; ok && had.isOf(changed) {
				now[row] = had
			} else {
				other = append(other, row)
			}
		}
		return now, other, rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	const oneByOne = 100
	if len(other) > oneByOne {
		return now, s.readRows(ctx, now, `kind=?`, kind)
	}
	for _, row := range other {
		if err := s.readRows(ctx, now, `rowid=? AND kind=?`, row, kind); err != nil {
			return nil, err
		}
	}
	return now, nil
}

func (s *Store) readRows(ctx context.Context, into map[int64]keptRecord, which string, args ...any) error {
	return s.eachRowLocked(ctx, which, args, func(row storedRow, err error) error {
		if err == nil {
			into[row.number()] = keptRecord{changed: row.changedAt(), rec: row.record()}
		}
		return err
	})
}

// eachRowLocked reads the records that a condition is true for, in no order. found also gets the
// error of a record that can not be read, and can go on by giving nil back.
func (s *Store) eachRowLocked(ctx context.Context, which string, args []any, found func(storedRow, error) error) error {
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT rowid, kind, id, props_json, created_at, updated_at, epoch FROM records WHERE `+which, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id, raw, created, updated string
		var row, epoch int64
		if err := rows.Scan(&row, &kind, &id, &raw, &created, &updated, &epoch); err != nil {
			return err
		}
		rec, err := decodeRecord(kind, id, raw, created, updated, epoch)
		if err := found(storedRow{row: row, changed: updated, rec: rec}, err); err != nil {
			return err
		}
	}
	return rows.Err()
}
