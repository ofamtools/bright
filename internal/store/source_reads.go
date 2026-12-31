package store

import (
	"context"
	"database/sql"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// sourceReadSchema is the list of the times that Mabuchii read a source such as GitHub by itself.
// It is no kind of record: a read that found nothing new must leave no step in the history.
const sourceReadSchema = `
CREATE TABLE IF NOT EXISTS source_reads (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	source   TEXT NOT NULL,
	account  TEXT NOT NULL DEFAULT '',
	at       TEXT NOT NULL,
	took_ms  INTEGER NOT NULL DEFAULT 0,
	items    INTEGER NOT NULL DEFAULT 0,
	changed  INTEGER NOT NULL DEFAULT 0,
	used     INTEGER NOT NULL DEFAULT 0,
	left     INTEGER NOT NULL DEFAULT 0,
	most     INTEGER NOT NULL DEFAULT 0,
	error    TEXT NOT NULL DEFAULT '',
	note     TEXT NOT NULL DEFAULT '',
	asked    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_source_reads ON source_reads(source, id);
`

// sourceReadsKept is how many reads of a source stay in the list.
const sourceReadsKept = 200

// AddSourceRead writes down one read, and drops the oldest ones.
func (s *Store) AddSourceRead(ctx context.Context, r domain.SourceRead) error {
	_, err := s.execMessage(ctx, `INSERT INTO source_reads(source, account, at, took_ms, items, changed, used, left, most, error, note) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		r.Source, r.Account, r.At.UTC().Format(checkTime), r.Took.Milliseconds(), r.Items, r.Changed, r.Used, r.Left, r.Max, r.Error, r.Note)
	if err != nil {
		return err
	}
	_, err = s.execMessage(ctx, `DELETE FROM source_reads WHERE source=? AND asked=0 AND id <= (SELECT id FROM source_reads WHERE source=? AND asked=0 ORDER BY id DESC LIMIT 1 OFFSET ?)`, r.Source, r.Source, sourceReadsKept)
	s.sideWritten(ctx)
	return err
}

// askedByHand marks the word of an owner who asked for a read, not of a page that opened.
const askedByHand = "by hand"

// AskSourceRead leaves word for the reader to read now. One word is enough. byHand says that
// the owner asked for it: then it also reads what it would leave alone for a while.
func (s *Store) AskSourceRead(ctx context.Context, source string, at time.Time, byHand bool) error {
	note := ""
	if byHand {
		note = askedByHand
		if _, err := s.execMessage(ctx, `UPDATE source_reads SET note=? WHERE source=? AND asked=1`, note, source); err != nil {
			return err
		}
	}
	_, err := s.execMessage(ctx, `INSERT INTO source_reads(source, at, asked, note) SELECT ?, ?, 1, ? WHERE NOT EXISTS (SELECT 1 FROM source_reads WHERE source=? AND asked=1)`, source, at.UTC().Format(checkTime), note, source)
	s.sideWritten(ctx)
	return err
}

// TakeSourceAsk reports whether somebody asked for a read, and whether it was the owner, and
// takes the word away.
func (s *Store) TakeSourceAsk(ctx context.Context, source string) (asked, byHand bool, err error) {
	n, err := s.execMessage(ctx, `DELETE FROM source_reads WHERE source=? AND asked=1 AND note=?`, source, askedByHand)
	if err != nil {
		return false, false, err
	}
	m, err := s.execMessage(ctx, `DELETE FROM source_reads WHERE source=? AND asked=1`, source)
	if n+m > 0 {
		s.sideWritten(ctx)
	}
	return n+m > 0, n > 0, err
}

// SourceReads are the last reads of a source, the newest first. A read that somebody asked for
// and that has not started is among them.
func (s *Store) SourceReads(ctx context.Context, source string, limit int) ([]domain.SourceRead, error) {
	found, err := s.sourceReads(ctx, `WHERE source=? ORDER BY id DESC LIMIT ?`, source, limit)
	return found[source], err
}

// allSourceReads are those of every source, the newest first.
func (s *Store) allSourceReads(ctx context.Context) (map[string][]domain.SourceRead, error) {
	return s.sourceReads(ctx, `ORDER BY id DESC`)
}

func (s *Store) sourceReads(ctx context.Context, which string, args ...any) (map[string][]domain.SourceRead, error) {
	out := map[string][]domain.SourceRead{}
	err := s.eachRow(ctx, `SELECT source, id, account, at, took_ms, items, changed, used, left, most, error, note, asked FROM source_reads `+which, func(rows *sql.Rows) error {
		var r domain.SourceRead
		var at string
		var ms int64
		if err := rows.Scan(&r.Source, &r.ID, &r.Account, &at, &ms, &r.Items, &r.Changed, &r.Used, &r.Left, &r.Max, &r.Error, &r.Note, &r.Asked); err != nil {
			return err
		}
		r.At, _ = time.Parse(checkTime, at)
		r.Took = time.Duration(ms) * time.Millisecond
		out[r.Source] = append(out[r.Source], r)
		return nil
	}, args...)
	return out, err
}
