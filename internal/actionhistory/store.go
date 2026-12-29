package actionhistory

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	TrackSetting             = "history.track_actions"
	IncludeNavigationSetting = "history.include_navigation"
	MaxEntriesSetting        = "history.max_entries"
	DefaultMaxEntries        = 1000
	DefaultListLimit         = 50
	ranAtTime                = "2006-01-02T15:04:05.000000000Z" // sorts as text
)

// Schema defines the SQLite action_history table and its lookup indexes.
const Schema = `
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

type Getter interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
}

type Store interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
	Upsert(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error)
	RecordActionHistory(ctx context.Context, entry domain.ActionHistoryEntry) error
	ListActionHistory(ctx context.Context, query string, limit int) ([]domain.ActionHistoryEntry, error)
	GetActionHistory(ctx context.Context, id string) (domain.ActionHistoryEntry, bool, error)
	ClearActionHistory(ctx context.Context) (int, error)
}

type (
	ExecFn    func(ctx context.Context, query string, args ...any) (int64, error)
	EachRowFn func(ctx context.Context, query string, scan func(*sql.Rows) error, args ...any) error
)

func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "ahist-" + hex.EncodeToString(b[:])
}

func settingBool(ctx context.Context, g Getter, id string, def bool) bool {
	if g == nil {
		return false
	}
	if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
		if raw, ok := rec.Props["value"]; ok && raw != nil {
			return rec.BoolProp("value")
		}
	}
	return def
}

func TrackEnabled(ctx context.Context, g Getter) bool { return settingBool(ctx, g, TrackSetting, true) }
func IncludeNavigation(ctx context.Context, g Getter) bool {
	return settingBool(ctx, g, IncludeNavigationSetting, false)
}

func MaxEntries(ctx context.Context, g Getter) int {
	if g != nil {
		if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: MaxEntriesSetting}); err == nil && rec.IntProp("value") > 0 {
			return rec.IntProp("value")
		}
	}
	return DefaultMaxEntries
}

const selectCols = `SELECT id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, ran_at, duration_ms FROM action_history`

func Record(ctx context.Context, exec ExecFn, maxEntries int, e domain.ActionHistoryEntry) error {
	if strings.TrimSpace(e.ActionID) == "" {
		return nil
	}
	e.ID, e.ArgsJSON, e.Status = cmp.Or(strings.TrimSpace(e.ID), NewID()), cmp.Or(strings.TrimSpace(e.ArgsJSON), "{}"), cmp.Or(strings.TrimSpace(e.Status), "ok")
	if e.RanAt.IsZero() {
		e.RanAt = time.Now().UTC()
	}
	if _, err := exec(ctx, `INSERT INTO action_history(id, action_id, args_json, surface, status, message, pane_id, task_id, project_id, ran_at, duration_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.ActionID, e.ArgsJSON, e.Surface, e.Status, e.Message, e.PaneID, e.TaskID, e.ProjectID, e.RanAt.UTC().Format(ranAtTime), e.DurationMs); err != nil {
		return err
	}
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	_, err := exec(ctx, `DELETE FROM action_history WHERE id NOT IN (SELECT id FROM action_history ORDER BY ran_at DESC, rowid DESC LIMIT ?)`, maxEntries)
	return err
}

func List(ctx context.Context, each EachRowFn, query string, limit int) ([]domain.ActionHistoryEntry, error) {
	if limit <= 0 {
		limit = DefaultListLimit
	}
	var out []domain.ActionHistoryEntry
	scan := func(rows *sql.Rows) error { e, err := scanEntry(rows); out = append(out, e); return err }
	if q := strings.ToLower(strings.TrimSpace(query)); q != "" {
		like := "%" + q + "%"
		return out, each(ctx, selectCols+` WHERE LOWER(action_id) LIKE ? OR LOWER(args_json) LIKE ? OR LOWER(message) LIKE ? ORDER BY ran_at DESC, rowid DESC LIMIT ?`, scan, like, like, like, limit)
	}
	return out, each(ctx, selectCols+` ORDER BY ran_at DESC, rowid DESC LIMIT ?`, scan, limit)
}

func Get(ctx context.Context, each EachRowFn, id string) (domain.ActionHistoryEntry, bool, error) {
	if id = strings.TrimSpace(id); id == "" {
		return domain.ActionHistoryEntry{}, false, nil
	}
	var found domain.ActionHistoryEntry
	ok := false
	err := each(ctx, selectCols+` WHERE id=? LIMIT 1`, func(rows *sql.Rows) error {
		e, err := scanEntry(rows)
		if err == nil {
			found, ok = e, true
		}
		return err
	}, id)
	return found, ok, err
}

func Clear(ctx context.Context, exec ExecFn) (int, error) {
	n, err := exec(ctx, `DELETE FROM action_history`)
	return int(n), err
}

func scanEntry(rows *sql.Rows) (domain.ActionHistoryEntry, error) {
	var e domain.ActionHistoryEntry
	var ranAt string
	if err := rows.Scan(&e.ID, &e.ActionID, &e.ArgsJSON, &e.Surface, &e.Status, &e.Message, &e.PaneID, &e.TaskID, &e.ProjectID, &ranAt, &e.DurationMs); err != nil {
		return domain.ActionHistoryEntry{}, err
	}
	e.RanAt, _ = time.Parse(time.RFC3339Nano, ranAt)
	return e, nil
}
