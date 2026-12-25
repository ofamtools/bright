package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"bright/internal/domain"
)

// The okay for a message is kept apart from its record. Every record can be edited by every
// agent and undone, so a record that says "approved" proves nothing.
const messageSchema = `
CREATE TABLE IF NOT EXISTS message_okays (
	message_id  TEXT PRIMARY KEY,
	text        TEXT NOT NULL,
	urgent      INTEGER NOT NULL DEFAULT 0,
	force       INTEGER NOT NULL DEFAULT 0,
	approved_at TEXT NOT NULL,
	sent_at     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_messages_open ON records(created_at)
	WHERE kind='message' AND json_extract(props_json,'$.state') IN ('waiting','approved');
`

// ErrMessageSent is returned for a message that already went to its pane.
var ErrMessageSent = errors.New("the message was already sent")

// MessageOkay is the okay for one message, for exactly this text. Urgent does not wait for the
// end of the agent's turn. Force does not look at the input box either.
type MessageOkay struct {
	Text          string
	Urgent, Force bool
	Sent          bool
}

// OpenMessages lists the messages that are not sent or dropped, the oldest first.
func (s *Store) OpenMessages(ctx context.Context) ([]domain.Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id FROM records
		WHERE kind='message' AND json_extract(props_json,'$.state') IN ('waiting','approved')
		ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	out := make([]domain.Record, 0, len(ids))
	for _, id := range ids {
		rec, err := s.getLocked(ctx, domain.Ref{Kind: "message", ID: id})
		if err != nil {
			return nil, err
		}
		if !rec.BoolProp("archived") {
			out = append(out, rec)
		}
	}
	return out, nil
}

// OkayMessage stores the user's okay. It replaces an earlier one unless the message went out.
func (s *Store) OkayMessage(ctx context.Context, id string, okay MessageOkay) error {
	n, err := s.execMessage(ctx, `INSERT INTO message_okays(message_id, text, urgent, force, approved_at) VALUES(?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET text=excluded.text, urgent=excluded.urgent, force=excluded.force,
			approved_at=excluded.approved_at WHERE sent_at=''`,
		id, okay.Text, okay.Urgent, okay.Force, time.Now().UTC().Format(time.RFC3339Nano))
	if err == nil && n == 0 {
		err = ErrMessageSent
	}
	return err
}

// MessageOkayFor returns the okay of a message, if it has one.
func (s *Store) MessageOkayFor(ctx context.Context, id string) (MessageOkay, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return MessageOkay{}, false, err
	}
	var okay MessageOkay
	var sentAt string
	err = db.QueryRowContext(ctx, `SELECT text, urgent, force, sent_at FROM message_okays WHERE message_id=?`, id).
		Scan(&okay.Text, &okay.Urgent, &okay.Force, &sentAt)
	if errors.Is(err, sql.ErrNoRows) {
		return MessageOkay{}, false, nil
	}
	okay.Sent = sentAt != ""
	return okay, err == nil, err
}

// TakeBackOkay removes the okay of a message that did not go out yet.
func (s *Store) TakeBackOkay(ctx context.Context, id string) error {
	if _, err := s.execMessage(ctx, `DELETE FROM message_okays WHERE message_id=? AND sent_at=''`, id); err != nil {
		return err
	}
	_, sent, err := s.MessageOkayFor(ctx, id)
	if err == nil && sent {
		err = ErrMessageSent
	}
	return err
}

// ClaimMessage marks a message with an okay for this text as sent. Only one caller gets true,
// so a message goes out at most once, also after an undo or a crash.
func (s *Store) ClaimMessage(ctx context.Context, id, text string) (bool, error) {
	n, err := s.execMessage(ctx, `UPDATE message_okays SET sent_at=? WHERE message_id=? AND text=? AND sent_at=''`,
		time.Now().UTC().Format(time.RFC3339Nano), id, text)
	return n == 1, err
}

// ReleaseMessage undoes a claim: the pane did not take the message.
func (s *Store) ReleaseMessage(ctx context.Context, id string) error {
	_, err := s.execMessage(ctx, `UPDATE message_okays SET sent_at='' WHERE message_id=?`, id)
	return err
}

func (s *Store) execMessage(ctx context.Context, query string, args ...any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
