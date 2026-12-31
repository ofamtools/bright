package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// summaryAskSchema is where an older Mabuchii kept the line of turns whose summary somebody asked to
// make again. They are records of summary_ask now, named after the turn, and foldTelemetry takes
// over what is here. Who asks may be another process than the one that makes the summaries, and
// neither may lose it.
const summaryAskSchema = `
CREATE TABLE IF NOT EXISTS summary_asks (
	turn_id  TEXT PRIMARY KEY,
	asked_at TEXT NOT NULL,
	asked_by TEXT NOT NULL,
	pane_id  TEXT NOT NULL DEFAULT ''
);
`

// summaryAskedAt is SQL for when a turn was asked for, written as summary_calls writes its times.
// Anybody can edit the record: without a time that can be read it is empty, so every try counts.
const summaryAskedAt = `COALESCE(strftime('%Y-%m-%dT%H:%M:%fZ', json_extract(props_json,'$.askedAt')),'')`

// SummaryAsk is the wish of somebody to make a summary again.
type SummaryAsk struct {
	TurnID, By, PaneID string
	At                 time.Time
}

// AskForSummary puts a turn in the line. One that is there already keeps its place.
func (s *Store) AskForSummary(ctx context.Context, ask SummaryAsk) error {
	at := ask.At.UTC().Format(checkTime)
	raw, err := json.Marshal(map[string]any{"actor": telemetryActor, "title": ask.TurnID, "turnId": ask.TurnID, "by": ask.By, "paneId": ask.PaneID, "askedAt": at})
	if err != nil {
		return err
	}
	_, err = s.writeTelemetry(ctx, summaryAskKind, `INSERT OR IGNORE INTO records(kind, id, props_json, created_at, updated_at) VALUES(?1,?2,?3,?4,?4) RETURNING id`,
		summaryAskKind, ask.TurnID, string(raw), at)
	return err
}

// DropSummaryAsk takes a turn out of the line.
func (s *Store) DropSummaryAsk(ctx context.Context, turnID string) error {
	_, err := s.writeTelemetry(ctx, summaryAskKind, `DELETE FROM records WHERE kind=? AND id=? RETURNING id`, summaryAskKind, turnID)
	return err
}

// endSummaryAsk takes a turn out of the line after a try that was the last one: it has its
// summary, somebody stopped it, or it failed as often as Mabuchii tries.
func (s *Store) endSummaryAsk(ctx context.Context, turnID, result string) error {
	_, err := s.writeTelemetry(ctx, summaryAskKind, `DELETE FROM records WHERE kind=?1 AND id=?2 AND (?3 IN ('made','stopped')
		OR (SELECT COUNT(*) FROM summary_calls c WHERE c.turn_id=?2 AND c.result='failed' AND c.called_at>=`+summaryAskedAt+`)>=?4) RETURNING id`,
		summaryAskKind, turnID, result, summaryTries)
	return err
}

// SummaryAsks is the line, the first one first.
func (s *Store) SummaryAsks(ctx context.Context) ([]SummaryAsk, error) {
	return s.summaryAsks(ctx, ``)
}

// SummaryAsksToTry is the line without those that failed a short while ago.
func (s *Store) SummaryAsksToTry(ctx context.Context, now time.Time) ([]SummaryAsk, error) {
	return s.summaryAsks(ctx, ` AND NOT EXISTS (SELECT 1 FROM summary_calls c WHERE c.turn_id=a.id AND c.result='failed' AND c.called_at>=a.asked_at AND c.called_at>=?)`,
		now.Add(-summaryTryAgain).UTC().Format(checkTime))
}

func (s *Store) summaryAsks(ctx context.Context, which string, args ...any) ([]SummaryAsk, error) {
	var out []SummaryAsk
	err := s.eachRow(ctx, `SELECT a.id, a.asked_at, a.asked_by, a.pane_id
		FROM (SELECT id, rowid AS place, `+summaryAskedAt+` AS asked_at, COALESCE(json_extract(props_json,'$.by'),'') AS asked_by, COALESCE(json_extract(props_json,'$.paneId'),'') AS pane_id
			FROM records WHERE kind='`+summaryAskKind+`') a JOIN records r ON r.kind='turn' AND r.id=a.id WHERE 1 `+which+` ORDER BY a.asked_at, a.place`, func(rows *sql.Rows) error {
		var ask SummaryAsk
		var at string
		err := rows.Scan(&ask.TurnID, &at, &ask.By, &ask.PaneID)
		ask.At, _ = time.Parse(checkTime, at) // zero when the record has none
		out = append(out, ask)
		return err
	}, args...)
	return out, err
}
