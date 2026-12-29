package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// aiCallSchema is the list of every AI call that Bright makes itself. It is no kind of record:
// a call would fill the history, and each one would redraw every window.
const aiCallSchema = `
CREATE TABLE IF NOT EXISTS ai_calls (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	kind        TEXT NOT NULL,
	about       TEXT NOT NULL DEFAULT '',
	refs        TEXT NOT NULL DEFAULT '[]',
	started_by  TEXT NOT NULL DEFAULT '',
	by_pane     TEXT NOT NULL DEFAULT '',
	harness     TEXT NOT NULL DEFAULT '',
	model       TEXT NOT NULL DEFAULT '',
	started_at  TEXT NOT NULL,
	ended_at    TEXT NOT NULL DEFAULT '',
	deadline    TEXT NOT NULL,
	state       TEXT NOT NULL,
	stop_asked  INTEGER NOT NULL DEFAULT 0,
	price       REAL,
	tokens_in   INTEGER NOT NULL DEFAULT 0,
	tokens_out  INTEGER NOT NULL DEFAULT 0,
	on_plan     INTEGER NOT NULL DEFAULT 0,
	result      TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	text_state  TEXT NOT NULL,
	rules       TEXT NOT NULL DEFAULT '',
	question    TEXT NOT NULL DEFAULT '',
	answer      TEXT NOT NULL DEFAULT '',
	pid         INTEGER NOT NULL DEFAULT 0,
	name        TEXT NOT NULL DEFAULT '',
	run_id      TEXT NOT NULL DEFAULT '',
	run         TEXT NOT NULL DEFAULT '',
	size        TEXT NOT NULL DEFAULT '',
	nth         INTEGER NOT NULL DEFAULT 0,
	most        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_ai_calls_started ON ai_calls(started_at);
CREATE INDEX IF NOT EXISTS idx_ai_calls_running ON ai_calls(id) WHERE state='running';
CREATE INDEX IF NOT EXISTS idx_ai_calls_texts ON ai_calls(started_at) WHERE text_state='kept';
`

// addAIUse adds what a call used to a database that had the first form of the table.
func addAIUse(db *sql.DB) error {
	return errors.Join(
		addColumn(db, "ai_calls", "price", "REAL"),
		addColumn(db, "ai_calls", "tokens_in", "INTEGER NOT NULL DEFAULT 0"),
		addColumn(db, "ai_calls", "tokens_out", "INTEGER NOT NULL DEFAULT 0"),
		addColumn(db, "ai_calls", "on_plan", "INTEGER NOT NULL DEFAULT 0"),
	)
}

const (
	aiCallHead = `id, kind, about, refs, started_by, by_pane, harness, model, started_at, ended_at, deadline, state, stop_asked, price, tokens_in, tokens_out, on_plan, result, error, text_state, pid, name, run_id, run, size, nth, most`
	aiCallText = `, rules, question, answer`
	aiNoText   = `, '', '', ''`
)

// BeginAICall writes down a call before it is made, and gives it its number.
func (s *Store) BeginAICall(ctx context.Context, c domain.AICall) (int64, error) {
	refs, err := json.Marshal(append([]domain.Ref{}, c.Refs...))
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, `INSERT INTO ai_calls(kind, about, refs, started_by, by_pane, harness, model, started_at, deadline, state, text_state, rules, question, pid, name, run_id, run, size, nth, most)
		VALUES(?,?,?,?,?,?,?,?,?,'running',?,?,?,?,?,?,?,?,?,?)`,
		c.Kind, c.About, string(refs), c.StartedBy, c.ByPane, c.Harness, c.Model, c.StartedAt.UTC().Format(checkTime), c.Deadline.UTC().Format(checkTime),
		c.TextState, c.Rules, c.Question, c.PID, c.Name, c.RunID, c.Run, c.Size, c.Nth, c.Most)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// EndAICall writes down how a call went.
func (s *Store) EndAICall(ctx context.Context, c domain.AICall) error {
	_, err := s.execMessage(ctx, `UPDATE ai_calls SET ended_at=?, state=?, harness=?, model=?, price=?, tokens_in=?, tokens_out=?, on_plan=?, result=?, error=?, answer=? WHERE id=? AND state='running'`,
		c.EndedAt.UTC().Format(checkTime), c.State, c.Harness, c.Model, c.Price, c.TokensIn, c.TokensOut, c.OnPlan, c.Result, c.Error, c.Answer, c.ID)
	return err
}

// AskAICallToStop leaves word for the Bright that waits for the answer. It is false for a call
// that does not run.
func (s *Store) AskAICallToStop(ctx context.Context, id int64) (bool, error) {
	n, err := s.execMessage(ctx, `UPDATE ai_calls SET stop_asked=1 WHERE id=? AND state='running'`, id)
	return n > 0, err
}

// AICallShouldStop reports whether somebody asked for that.
func (s *Store) AICallShouldStop(ctx context.Context, id int64) bool {
	ids, err := s.recordIDs(ctx, `SELECT id FROM ai_calls WHERE id=? AND stop_asked=1`, id)
	return err == nil && len(ids) > 0
}

// AICalls lists the calls without their texts: those that say that they run, then the last ones.
func (s *Store) AICalls(ctx context.Context, limit int) ([]domain.AICall, error) {
	return s.aiCalls(ctx, `SELECT `+aiCallHead+aiNoText+` FROM ai_calls WHERE state='running'
		OR id IN (SELECT id FROM ai_calls ORDER BY id DESC LIMIT ?) ORDER BY state='running' DESC, id DESC`, limit)
}

// AICall is one call with its texts.
func (s *Store) AICall(ctx context.Context, id int64) (domain.AICall, error) {
	out, err := s.aiCalls(ctx, `SELECT `+aiCallHead+aiCallText+` FROM ai_calls WHERE id=?`, id)
	if err != nil {
		return domain.AICall{}, err
	}
	if len(out) == 0 {
		return domain.AICall{}, ErrNotFound
	}
	return out[0], nil
}

// AICallTotals counts the calls since then by kind, with their tokens.
func (s *Store) AICallTotals(ctx context.Context, since time.Time) (map[string]domain.AIKindState, error) {
	out := map[string]domain.AIKindState{}
	err := s.eachRow(ctx, `SELECT kind, COUNT(*), SUM(tokens_in+tokens_out) FROM ai_calls WHERE started_at>=? GROUP BY kind`, func(rows *sql.Rows) error {
		var k domain.AIKindState
		err := rows.Scan(&k.Kind, &k.Today, &k.Tokens)
		out[k.Kind] = k
		return err
	}, since.UTC().Format(checkTime))
	return out, err
}

// EndLostAICalls closes the calls that nobody ended in time, because their Bright was gone.
func (s *Store) EndLostAICalls(ctx context.Context, now time.Time, why string) error {
	_, err := s.execMessage(ctx, `UPDATE ai_calls SET state='unfinished', error=? WHERE state='running' AND deadline<?`, why, now.UTC().Format(checkTime))
	return err
}

// ForgetAITexts removes the texts of calls that started before then. The calls stay.
func (s *Store) ForgetAITexts(ctx context.Context, before time.Time) error {
	_, err := s.execMessage(ctx, `UPDATE ai_calls SET rules='', question='', answer='', text_state='removed' WHERE text_state='kept' AND started_at<?`, before.UTC().Format(checkTime))
	return err
}

func (s *Store) aiCalls(ctx context.Context, query string, args ...any) ([]domain.AICall, error) {
	var out []domain.AICall
	err := s.eachRow(ctx, query, func(rows *sql.Rows) error {
		var c domain.AICall
		var refs, started, ended, deadline string
		var price sql.NullFloat64
		if err := rows.Scan(&c.ID, &c.Kind, &c.About, &refs, &c.StartedBy, &c.ByPane, &c.Harness, &c.Model, &started, &ended, &deadline, &c.State, &c.StopAsked, &price, &c.TokensIn, &c.TokensOut, &c.OnPlan,
			&c.Result, &c.Error, &c.TextState, &c.PID, &c.Name, &c.RunID, &c.Run, &c.Size, &c.Nth, &c.Most, &c.Rules, &c.Question, &c.Answer); err != nil {
			return err
		}
		c.StartedAt, _ = time.Parse(checkTime, started)
		c.EndedAt, _ = time.Parse(checkTime, ended)
		c.Deadline, _ = time.Parse(checkTime, deadline)
		if price.Valid {
			c.Price = &price.Float64
		}
		err := json.Unmarshal([]byte(refs), &c.Refs)
		out = append(out, c)
		return err
	}, args...)
	return out, err
}

func (s *Store) eachRow(ctx context.Context, query string, scan func(*sql.Rows) error, args ...any) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scanLocked(ctx, query, scan, args...)
}

// scanLocked is eachRow for a caller that holds mu.
func (s *Store) scanLocked(ctx context.Context, query string, scan func(*sql.Rows) error, args ...any) error {
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for err == nil && rows.Next() {
		err = scan(rows)
	}
	return errors.Join(err, rows.Err(), rows.Close())
}
