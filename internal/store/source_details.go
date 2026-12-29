package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// sourceDetailSchema keeps what the reader read of single things of a source, such as one pull
// request with its files and comments. It is no kind of record: it is a copy of what is
// elsewhere, read again whenever the owner looks, and must leave no step in the history.
const sourceDetailSchema = `
CREATE TABLE IF NOT EXISTS source_details (
	source TEXT NOT NULL,
	key    TEXT NOT NULL,
	at     TEXT NOT NULL DEFAULT '',
	body   BLOB,
	error  TEXT NOT NULL DEFAULT '',
	asked  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source, key)
);
`

// sourceDetailsKept is how many things of a source stay; the ones read longest ago go.
const sourceDetailsKept = 300

// AskSourceDetail leaves word for the reader to read one thing now.
func (s *Store) AskSourceDetail(ctx context.Context, source, key string) error {
	_, err := s.execMessage(ctx, `INSERT INTO source_details(source, key, asked) VALUES(?,?,1) ON CONFLICT(source, key) DO UPDATE SET asked=1`, source, key)
	return err
}

// SourceDetailAsks are the things that somebody asked the reader to read.
func (s *Store) SourceDetailAsks(ctx context.Context, source string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT key FROM source_details WHERE source=? AND asked=1 ORDER BY key`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// PutSourceDetail stores what was read of one thing, or why it could not be read. After an
// error the last good copy stays.
func (s *Store) PutSourceDetail(ctx context.Context, source string, d domain.SourceDetail) error {
	at := d.At.UTC().Format(checkTime)
	var err error
	if d.Error != "" {
		_, err = s.execMessage(ctx, `UPDATE source_details SET error=?, asked=0 WHERE source=? AND key=?`, d.Error, source, d.Key)
	} else {
		_, err = s.execMessage(ctx, `INSERT INTO source_details(source, key, at, body, error, asked) VALUES(?,?,?,?,'',0) ON CONFLICT(source, key) DO UPDATE SET at=excluded.at, body=excluded.body, error='', asked=0`, source, d.Key, at, d.Body)
	}
	if err != nil {
		return err
	}
	_, err = s.execMessage(ctx, `DELETE FROM source_details WHERE source=? AND asked=0 AND key IN (SELECT key FROM source_details WHERE source=? AND asked=0 ORDER BY at DESC LIMIT -1 OFFSET ?)`, source, source, sourceDetailsKept)
	return err
}

// SourceDetail is what is stored of one thing. ok is false when nothing is.
func (s *Store) SourceDetail(ctx context.Context, source, key string) (d domain.SourceDetail, ok bool, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return d, false, err
	}
	var at string
	d.Key = key
	err = db.QueryRowContext(ctx, `SELECT at, body, error, asked FROM source_details WHERE source=? AND key=?`, source, key).Scan(&at, &d.Body, &d.Error, &d.Asked)
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	if err != nil {
		return d, false, err
	}
	d.At, _ = time.Parse(checkTime, at)
	return d, true, nil
}
