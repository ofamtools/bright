package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// What the checker thinks of a message is kept apart from the message: agents read messages,
// and this is for the user. It never holds any text of the message.
const checkSchema = `
CREATE TABLE IF NOT EXISTS message_checks (
	message_id TEXT PRIMARY KEY,
	text_sum   TEXT NOT NULL,
	kind       TEXT NOT NULL,
	reason     TEXT NOT NULL,
	held       INTEGER NOT NULL,
	checked_at TEXT NOT NULL,
	seen       INTEGER NOT NULL DEFAULT 0
);
`

// MessageCheck is why a message is held or flagged. TextSum is a hash of the text that was
// checked; a changed text is checked again.
type MessageCheck struct {
	MessageID, TextSum, Kind, Reason string
	Held                             bool
	At                               time.Time
}

const checkTime = "2006-01-02T15:04:05.000Z" // sorts as text

// SaveCheck stores a check in place of an older one of the same message.
func (s *Store) SaveCheck(ctx context.Context, c MessageCheck) error {
	_, err := s.execMessage(ctx, `INSERT OR REPLACE INTO message_checks(message_id, text_sum, kind, reason, held, checked_at) VALUES(?,?,?,?,?,?)`,
		c.MessageID, c.TextSum, c.Kind, c.Reason, c.Held, c.At.UTC().Format(checkTime))
	s.checksChanged()
	return err
}

// checksChanged moves the epoch for who shows the checks. No record is another by it.
func (s *Store) checksChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moveEpochLocked()
}

// MarkCheckSeen takes a flag off the user's list.
func (s *Store) MarkCheckSeen(ctx context.Context, messageID string) error {
	_, err := s.execMessage(ctx, `UPDATE message_checks SET seen=1 WHERE message_id=?`, messageID)
	s.checksChanged()
	return err
}

// RemoveCheck forgets a check whose text is not there any more.
func (s *Store) RemoveCheck(ctx context.Context, messageID string) error {
	_, err := s.execMessage(ctx, `DELETE FROM message_checks WHERE message_id=?`, messageID)
	s.checksChanged()
	return err
}

// MessageCheckFor returns the check of a message, if something was found.
func (s *Store) MessageCheckFor(ctx context.Context, messageID string) (MessageCheck, bool, error) {
	out, err := s.messageChecks(ctx, `message_id=?`, messageID)
	if err != nil || len(out) == 0 {
		return MessageCheck{}, false, err
	}
	return out[0], true, nil
}

// OpenChecks lists what the user has not dealt with yet, the oldest first.
func (s *Store) OpenChecks(ctx context.Context) ([]MessageCheck, error) {
	return s.messageChecks(ctx, `seen=0`)
}

// HeldSince counts the messages that were held, without those of one kind.
func (s *Store) HeldSince(ctx context.Context, since time.Time, exceptKind string) (int, error) {
	out, err := s.messageChecks(ctx, `held=1 AND kind<>? AND checked_at>=?`, exceptKind, since.UTC().Format(checkTime))
	return len(out), err
}

func (s *Store) messageChecks(ctx context.Context, where string, args ...any) ([]MessageCheck, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT message_id, text_sum, kind, reason, held, checked_at FROM message_checks WHERE `+where+` ORDER BY checked_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	var out []MessageCheck
	for rows.Next() {
		var c MessageCheck
		var at string
		if err = rows.Scan(&c.MessageID, &c.TextSum, &c.Kind, &c.Reason, &c.Held, &at); err != nil {
			break
		}
		c.At, _ = time.Parse(checkTime, at)
		out = append(out, c)
	}
	return out, errors.Join(err, rows.Err(), rows.Close())
}

// MessagesSince lists the messages that arrived since then, the oldest first.
func (s *Store) MessagesSince(ctx context.Context, since time.Time) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT id FROM records WHERE kind='message' AND updated_at>=? AND created_at>=? ORDER BY rtrim(created_at,'Z'), rowid`, since.UTC().Format(time.RFC3339Nano), since.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	out := make([]domain.Record, 0, len(ids))
	for _, id := range ids {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "message", ID: id}); err == nil {
			out = append(out, rec)
		}
	}
	return out, nil
}

// IsMessageTurn reports whether Bright made this turn for a message.
func (s *Store) IsMessageTurn(ctx context.Context, turnID string) bool {
	ids, err := s.recordIDs(ctx, `SELECT id FROM records WHERE kind='message' AND json_extract(props_json,'$.turnId')=? LIMIT 1`, turnID)
	return err != nil || len(ids) > 0
}

// ChangedSince reports whether the work of these panes and tasks shows a change since then.
func (s *Store) ChangedSince(ctx context.Context, since time.Time, panesAndTasks ...string) (bool, error) {
	if len(panesAndTasks) == 0 {
		return false, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(panesAndTasks)), ",")
	args := []any{since.UTC().Format(time.RFC3339Nano)}
	for range 3 {
		for _, id := range panesAndTasks {
			args = append(args, id)
		}
	}
	ids, err := s.recordIDs(ctx, `SELECT id FROM records WHERE kind IN ('task','lane','document','worktree','pr','run') AND updated_at>=?
		AND (id IN (`+marks+`) OR json_extract(props_json,'$.paneId') IN (`+marks+`) OR json_extract(props_json,'$.taskId') IN (`+marks+`)) LIMIT 1`, args...)
	return len(ids) > 0, err
}

func (s *Store) recordIDs(ctx context.Context, query string, args ...any) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id sql.NullString
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id.String)
	}
	return ids, errors.Join(err, rows.Err(), rows.Close())
}
