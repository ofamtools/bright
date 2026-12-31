package store

import (
	"cmp"
	"context"
	"database/sql"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
)

const actionTime = "2006-01-02T15:04:05.000000000Z" // sorts as text

// actionHistorySchema is the list of the actions that ran.
const actionHistorySchema = `
CREATE TABLE IF NOT EXISTS action_history (
	id TEXT PRIMARY KEY, action_id TEXT NOT NULL, args_json TEXT NOT NULL DEFAULT '{}',
	surface TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'ok',
	message TEXT NOT NULL DEFAULT '', pane_id TEXT NOT NULL DEFAULT '',
	task_id TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '',
	ran_at TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_action_history_ran_at ON action_history(ran_at DESC);
CREATE INDEX IF NOT EXISTS idx_action_history_action_id ON action_history(action_id);
`

const selectActions = `SELECT id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, ran_at, duration_ms FROM action_history`

// RecordActionHistory writes down one action, and drops the oldest ones.
func (s *Store) RecordActionHistory(ctx context.Context, e domain.ActionHistoryEntry) error {
	if strings.TrimSpace(e.ActionID) == "" {
		return nil
	}
	e.ID, e.ArgsJSON, e.Status = cmp.Or(strings.TrimSpace(e.ID), actionhistory.NewID()), cmp.Or(strings.TrimSpace(e.ArgsJSON), "{}"), cmp.Or(strings.TrimSpace(e.Status), "ok")
	if e.RanAt.IsZero() {
		e.RanAt = time.Now().UTC()
	}
	most := actionhistory.MaxEntries(ctx, s)
	if _, err := s.execMessage(ctx, `INSERT INTO action_history(id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, ran_at, duration_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.ActionID, e.ArgsJSON, e.Surface, e.Status, e.Message, e.PaneID, e.TaskID, e.ProjectID, e.RanAt.UTC().Format(actionTime), e.DurationMs); err != nil {
		return err
	}
	_, err := s.execMessage(ctx, `DELETE FROM action_history WHERE id NOT IN (SELECT id FROM action_history ORDER BY ran_at DESC, rowid DESC LIMIT ?)`, most)
	return err
}

// ListActionHistory lists the last actions, the newest first. Search is a part of the action, its
// arguments or its message.
func (s *Store) ListActionHistory(ctx context.Context, search string, limit int) ([]domain.ActionHistoryEntry, error) {
	if limit <= 0 {
		limit = actionhistory.DefaultListLimit
	}
	if search = strings.ToLower(strings.TrimSpace(search)); search != "" {
		like := "%" + search + "%"
		return s.actions(ctx, `WHERE LOWER(action_id) LIKE ? OR LOWER(args_json) LIKE ? OR LOWER(message) LIKE ? ORDER BY ran_at DESC, rowid DESC LIMIT ?`, like, like, like, limit)
	}
	return s.actions(ctx, `ORDER BY ran_at DESC, rowid DESC LIMIT ?`, limit)
}

// GetActionHistory is one of them.
func (s *Store) GetActionHistory(ctx context.Context, id string) (domain.ActionHistoryEntry, bool, error) {
	found, err := s.actions(ctx, `WHERE id=? LIMIT 1`, strings.TrimSpace(id))
	if err != nil || len(found) == 0 {
		return domain.ActionHistoryEntry{}, false, err
	}
	return found[0], true, nil
}

// ClearActionHistory forgets them all, and says how many there were.
func (s *Store) ClearActionHistory(ctx context.Context) (int, error) {
	n, err := s.execMessage(ctx, `DELETE FROM action_history`)
	return int(n), err
}

func (s *Store) actions(ctx context.Context, which string, args ...any) (out []domain.ActionHistoryEntry, err error) {
	err = s.eachRow(ctx, selectActions+" "+which, func(rows *sql.Rows) error {
		var e domain.ActionHistoryEntry
		var ranAt string
		if err := rows.Scan(&e.ID, &e.ActionID, &e.ArgsJSON, &e.Surface, &e.Status, &e.Message, &e.PaneID, &e.TaskID, &e.ProjectID, &ranAt, &e.DurationMs); err != nil {
			return err
		}
		e.RanAt, _ = time.Parse(time.RFC3339Nano, ranAt)
		out = append(out, e)
		return nil
	}, args...)
	return out, err
}
