package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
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
	sent_at     TEXT NOT NULL DEFAULT '',
	pane_id     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_messages_open ON records(created_at)
	WHERE kind='message' AND json_extract(props_json,'$.state') IN ('waiting','approved');
`

// addColumn adds a column to the table of an older database.
func addColumn(db *sql.DB, table, column, kind string) error {
	has := func() (n int, err error) {
		err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, column).Scan(&n)
		return n, err
	}
	if n, err := has(); err != nil || n > 0 {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + kind); err != nil {
		if n, _ := has(); n > 0 {
			return nil // another process was faster
		}
		return fmt.Errorf("add %s to %s: %w", column, table, err)
	}
	return nil
}

// addOkayPane adds the pane to the okays of an older database. Those have none, and hold for
// the pane of their message.
func addOkayPane(db *sql.DB) error {
	return addColumn(db, "message_okays", "pane_id", `TEXT NOT NULL DEFAULT ''`)
}

// ErrMessageSent is returned for a message that already went to its pane.
var ErrMessageSent = errors.New("the message was already sent")

// MessageOkay is the okay for one message, for exactly this text and pane. Urgent does not wait for the
// end of the agent's turn. Force does not look at the input box either.
type MessageOkay struct {
	Text, PaneID  string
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
	// Times are stored without zeros at the end, and as text "28Z" comes after "2801Z".
	rows, err := db.QueryContext(ctx, `SELECT id FROM records
		WHERE kind='message' AND json_extract(props_json,'$.state') IN ('waiting','approved')
		ORDER BY rtrim(created_at,'Z'), rowid`)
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
	n, err := s.execMessage(ctx, `INSERT INTO message_okays(message_id, text, pane_id, urgent, force, approved_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET text=excluded.text, pane_id=excluded.pane_id, urgent=excluded.urgent, force=excluded.force,
			approved_at=excluded.approved_at WHERE sent_at=''`,
		id, okay.Text, okay.PaneID, okay.Urgent, okay.Force, time.Now().UTC().Format(time.RFC3339Nano))
	if err == nil && n == 0 {
		err = ErrMessageSent
	}
	return err
}

// OkayIfNone stores the courier's own okay. It never replaces one: that can be the user's, for
// another pane.
func (s *Store) OkayIfNone(ctx context.Context, id string, okay MessageOkay) error {
	_, err := s.execMessage(ctx, `INSERT INTO message_okays(message_id, text, pane_id, urgent, force, approved_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(message_id) DO NOTHING`,
		id, okay.Text, okay.PaneID, okay.Urgent, okay.Force, time.Now().UTC().Format(time.RFC3339Nano))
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
	err = db.QueryRowContext(ctx, `SELECT text, pane_id, urgent, force, sent_at FROM message_okays WHERE message_id=?`, id).
		Scan(&okay.Text, &okay.PaneID, &okay.Urgent, &okay.Force, &sentAt)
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

// TakeBackOkayFrom removes only an okay for this pane, not one that the user gave for another
// pane meanwhile.
func (s *Store) TakeBackOkayFrom(ctx context.Context, id, paneID string) error {
	_, err := s.execMessage(ctx, `DELETE FROM message_okays WHERE message_id=? AND pane_id IN ('', ?) AND sent_at=''`, id, paneID)
	return err
}

// ClaimMessage marks a message with an okay for this text and pane as sent. Only one caller
// gets true, so a message goes out at most once, also after an undo or a crash. The one
// statement also looks at the pane of the message itself, so a message that was moved a
// moment ago cannot go to its old pane.
func (s *Store) ClaimMessage(ctx context.Context, id, text, paneID string) (bool, error) {
	n, err := s.execMessage(ctx, `UPDATE message_okays SET sent_at=?
		WHERE message_id=? AND text=? AND pane_id IN ('', ?) AND sent_at=''
			AND EXISTS (SELECT 1 FROM records WHERE kind='message' AND id=? AND json_extract(props_json,'$.paneId')=?)`,
		time.Now().UTC().Format(time.RFC3339Nano), id, text, paneID, id, paneID)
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
	s.sideWrites++
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// sideState names a state of the tables that execMessage writes: our own writes, and what
// CheckOutside saw of others.
type sideState struct{ own, outside int64 }

// sideNow is false when nobody looks for the writes of other processes.
func (s *Store) sideNow() (sideState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sideState{own: s.sideWrites, outside: s.outside.seen()}, s.outside.looked()
}
