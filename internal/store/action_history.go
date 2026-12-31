package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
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
	page TEXT NOT NULL DEFAULT '', from_page TEXT NOT NULL DEFAULT '',
	focused_kind TEXT NOT NULL DEFAULT '', focused_id TEXT NOT NULL DEFAULT '',
	origin TEXT NOT NULL DEFAULT '',
	ran_at TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_action_history_ran_at ON action_history(ran_at DESC);
CREATE INDEX IF NOT EXISTS idx_action_history_action_id ON action_history(action_id);
CREATE INDEX IF NOT EXISTS idx_action_history_surface_ran ON action_history(surface, ran_at DESC);
`

func addActionHistoryColumns(db *sql.DB) error {
	err := errors.Join(
		addColumn(db, "action_history", "page", `TEXT NOT NULL DEFAULT ''`),
		addColumn(db, "action_history", "from_page", `TEXT NOT NULL DEFAULT ''`),
		addColumn(db, "action_history", "focused_kind", `TEXT NOT NULL DEFAULT ''`),
		addColumn(db, "action_history", "focused_id", `TEXT NOT NULL DEFAULT ''`),
		addColumn(db, "action_history", "origin", `TEXT NOT NULL DEFAULT ''`),
	)
	if err != nil {
		return err
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_action_history_surface_ran ON action_history(surface, ran_at DESC)`)
	return err
}

const selectActions = `SELECT id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, page, from_page, focused_kind, focused_id, origin, ran_at, duration_ms FROM action_history`

// RecordActionHistory writes down one action, and drops the oldest ones while preserving
// the configured TUI/owner retention floor.
func (s *Store) RecordActionHistory(ctx context.Context, e domain.ActionHistoryEntry) error {
	if strings.TrimSpace(e.ActionID) == "" {
		return nil
	}
	e.ID, e.ArgsJSON, e.Status = cmp.Or(strings.TrimSpace(e.ID), actionhistory.NewID()), cmp.Or(strings.TrimSpace(e.ArgsJSON), "{}"), cmp.Or(strings.TrimSpace(e.Status), "ok")
	if e.RanAt.IsZero() {
		e.RanAt = time.Now().UTC()
	}
	most := actionhistory.MaxEntries(ctx, s)
	tuiMin := min(actionhistory.TuiMinEntries(ctx, s), most)
	if _, err := s.execMessage(ctx, `INSERT INTO action_history(id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, page, from_page, focused_kind, focused_id, origin, ran_at, duration_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.ActionID, e.ArgsJSON, e.Surface, e.Status, e.Message, e.PaneID, e.TaskID, e.ProjectID, e.Page, e.FromPage, e.FocusedKind, e.FocusedID, e.Origin, e.RanAt.UTC().Format(actionTime), e.DurationMs); err != nil {
		return err
	}
	if tuiMin <= 0 {
		_, err := s.execMessage(ctx, `DELETE FROM action_history WHERE id NOT IN (SELECT id FROM action_history ORDER BY ran_at DESC, rowid DESC LIMIT ?)`, most)
		return err
	}
	_, err := s.execMessage(ctx, `
		WITH protected AS (
			SELECT id FROM action_history
			WHERE surface IN ('tui', 'picker', 'web') OR origin = 'user' OR status = 'mark'
			ORDER BY ran_at DESC, rowid DESC
			LIMIT ?
		),
		rest AS (
			SELECT id FROM action_history
			WHERE id NOT IN (SELECT id FROM protected)
			ORDER BY ran_at DESC, rowid DESC
			LIMIT MAX(0, ? - (SELECT COUNT(*) FROM protected))
		)
		DELETE FROM action_history
		WHERE id NOT IN (SELECT id FROM protected UNION ALL SELECT id FROM rest)`,
		tuiMin, most)
	return err
}

// ListActionHistory lists the last actions, the newest first. Search is a part of the action, its
// arguments or its message.
func (s *Store) ListActionHistory(ctx context.Context, search string, limit int) ([]domain.ActionHistoryEntry, error) {
	return s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Query: search, Limit: limit})
}

// ListActionHistoryFiltered lists matching actions newest-first with optional search, surface,
// page, and origin filters.
func (s *Store) ListActionHistoryFiltered(ctx context.Context, f domain.ActionHistoryFilter) ([]domain.ActionHistoryEntry, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = actionhistory.DefaultListLimit
	}
	var conds []string
	var args []any
	if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(LOWER(action_id) LIKE ? OR LOWER(args_json) LIKE ? OR LOWER(message) LIKE ? OR LOWER(page) LIKE ? OR LOWER(from_page) LIKE ?)`)
		args = append(args, like, like, like, like, like)
	}
	if surf := strings.ToLower(strings.TrimSpace(f.Surface)); surf != "" {
		conds = append(conds, `LOWER(surface) = ?`)
		args = append(args, surf)
	}
	if pg := strings.ToLower(strings.TrimSpace(f.Page)); pg != "" {
		conds = append(conds, `LOWER(page) = ?`)
		args = append(args, pg)
	}
	if orig := strings.ToLower(strings.TrimSpace(f.Origin)); orig != "" {
		conds = append(conds, `LOWER(origin) = ?`)
		args = append(args, orig)
	}
	var clause strings.Builder
	if len(conds) > 0 {
		clause.WriteString("WHERE ")
		clause.WriteString(strings.Join(conds, " AND "))
		clause.WriteByte(' ')
	}
	clause.WriteString("ORDER BY ran_at DESC, rowid DESC LIMIT ?")
	args = append(args, limit)
	return s.actions(ctx, clause.String(), args...)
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
		if err := rows.Scan(&e.ID, &e.ActionID, &e.ArgsJSON, &e.Surface, &e.Status, &e.Message, &e.PaneID, &e.TaskID, &e.ProjectID, &e.Page, &e.FromPage, &e.FocusedKind, &e.FocusedID, &e.Origin, &ranAt, &e.DurationMs); err != nil {
			return err
		}
		e.RanAt, _ = time.Parse(time.RFC3339Nano, ranAt)
		out = append(out, e)
		return nil
	}, args...)
	return out, err
}
