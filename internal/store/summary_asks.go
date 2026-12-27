package store

import (
	"context"
	"database/sql"
	"time"
)

// summaryAskSchema is the line of turns whose summary somebody asked to make again. Who asks may be
// another process than the one that makes the summaries, and neither may lose it.
const summaryAskSchema = `
CREATE TABLE IF NOT EXISTS summary_asks (
	turn_id  TEXT PRIMARY KEY,
	asked_at TEXT NOT NULL,
	asked_by TEXT NOT NULL,
	pane_id  TEXT NOT NULL DEFAULT ''
);
`

// SummaryAsk is the wish of somebody to make a summary again.
type SummaryAsk struct {
	TurnID, By, PaneID string
	At                 time.Time
}

// AskForSummary puts a turn in the line. One that is there already keeps its place.
func (s *Store) AskForSummary(ctx context.Context, ask SummaryAsk) error {
	_, err := s.execMessage(ctx, `INSERT OR IGNORE INTO summary_asks(turn_id, asked_at, asked_by, pane_id) VALUES(?,?,?,?)`,
		ask.TurnID, ask.At.UTC().Format(checkTime), ask.By, ask.PaneID)
	return err
}

// DropSummaryAsk takes a turn out of the line.
func (s *Store) DropSummaryAsk(ctx context.Context, turnID string) error {
	_, err := s.execMessage(ctx, `DELETE FROM summary_asks WHERE turn_id=?`, turnID)
	return err
}

// endSummaryAsk takes a turn out of the line after a try that was the last one: it has its
// summary, somebody stopped it, or it failed as often as Bright tries.
func (s *Store) endSummaryAsk(ctx context.Context, turnID, result string) error {
	_, err := s.execMessage(ctx, `DELETE FROM summary_asks WHERE turn_id=?1 AND (?2 IN ('made','stopped')
		OR (SELECT COUNT(*) FROM summary_calls c WHERE c.turn_id=?1 AND c.result='failed' AND c.called_at>=asked_at)>=?3)`, turnID, result, summaryTries)
	return err
}

// SummaryAsks is the line, the first one first.
func (s *Store) SummaryAsks(ctx context.Context) ([]SummaryAsk, error) {
	return s.summaryAsks(ctx, ``)
}

// SummaryAsksToTry is the line without those that failed a short while ago.
func (s *Store) SummaryAsksToTry(ctx context.Context, now time.Time) ([]SummaryAsk, error) {
	return s.summaryAsks(ctx, `WHERE NOT EXISTS (SELECT 1 FROM summary_calls c WHERE c.turn_id=a.turn_id AND c.result='failed' AND c.called_at>=a.asked_at AND c.called_at>=?)`,
		now.Add(-summaryTryAgain).UTC().Format(checkTime))
}

func (s *Store) summaryAsks(ctx context.Context, which string, args ...any) ([]SummaryAsk, error) {
	var out []SummaryAsk
	err := s.eachRow(ctx, `SELECT a.turn_id, a.asked_at, a.asked_by, a.pane_id FROM summary_asks a JOIN records r ON r.kind='turn' AND r.id=a.turn_id `+which+` ORDER BY a.asked_at, a.rowid`, func(rows *sql.Rows) error {
		var ask SummaryAsk
		var at string
		err := rows.Scan(&ask.TurnID, &at, &ask.By, &ask.PaneID)
		if err == nil {
			ask.At, err = time.Parse(checkTime, at)
		}
		out = append(out, ask)
		return err
	}, args...)
	return out, err
}
