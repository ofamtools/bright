package store

import (
	"context"
	"time"

	"bright/internal/domain"
)

// summaryCallSchema remembers each try to summarize a turn by itself.
const summaryCallSchema = `
CREATE TABLE IF NOT EXISTS summary_calls (
	called_at TEXT NOT NULL,
	turn_id   TEXT NOT NULL,
	result    TEXT NOT NULL,
	cost      REAL NOT NULL DEFAULT 0,
	note      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_summary_calls_turn ON summary_calls(turn_id);
CREATE INDEX IF NOT EXISTS idx_summary_calls_at ON summary_calls(called_at);
`

// The results of a try.
const (
	SummaryMade    = "made"
	SummaryFailed  = "failed"  // no usable answer; tried again later, a few times
	SummaryRefused = "refused" // the model itself has a problem; the turn goes on waiting
	SummaryStopped = "stopped" // you stopped it, so it is not tried again
	SummaryNoText  = "no text" // nothing to summarize, until the turn changes
)

const (
	summaryTries    = 3
	summaryTryAgain = 10 * time.Minute
)

// TurnsToSummarize lists whole turns without a summary that were made since then and did not
// change after quiet. Those that were tried least come first, then the oldest.
func (s *Store) TurnsToSummarize(ctx context.Context, since, quiet, now time.Time, limit int) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT r.id FROM records r LEFT JOIN (
			SELECT turn_id, COUNT(*) AS tries, SUM(result IN ('made','stopped')) AS made, SUM(result='failed') AS failed,
				MAX(CASE result WHEN 'failed' THEN called_at END) AS failed_at, MAX(CASE result WHEN 'no text' THEN called_at END) AS empty_at
			FROM summary_calls GROUP BY turn_id) c ON c.turn_id=r.id
		WHERE r.kind='turn' AND r.updated_at>=?1 AND r.created_at>=?1 AND r.updated_at<=?2
			AND json_extract(r.props_json,'$.textState')='whole' AND COALESCE(TRIM(json_extract(r.props_json,'$.summary')),'')=''
			AND COALESCE(json_extract(r.props_json,'$.archived'),0)=0
			AND (c.turn_id IS NULL OR c.made=0 AND c.failed<?3 AND COALESCE(c.failed_at,'')<?4 AND COALESCE(c.empty_at,'')<r.updated_at)
		ORDER BY COALESCE(c.tries,0), r.created_at, r.id LIMIT ?5`,
		since.UTC().Format(time.RFC3339Nano), quiet.UTC().Format(time.RFC3339Nano), summaryTries, now.Add(-summaryTryAgain).UTC().Format(checkTime), limit)
	if err != nil {
		return nil, err
	}
	return s.turnsByID(ctx, ids)
}

// SaveSummaryCall keeps how a try went, and its price in dollars.
func (s *Store) SaveSummaryCall(ctx context.Context, turnID, result string, cost float64, note string, now time.Time) error {
	_, err := s.execMessage(ctx, `INSERT INTO summary_calls(called_at, turn_id, result, cost, note) VALUES(?,?,?,?,?)`,
		now.UTC().Format(checkTime), turnID, result, cost, note)
	return err
}

// SummaryCallsSince counts the tries that asked a model, or would have.
func (s *Store) SummaryCallsSince(ctx context.Context, since time.Time) (int, error) {
	ids, err := s.recordIDs(ctx, `SELECT turn_id FROM summary_calls WHERE result<>'no text' AND called_at>=?`, since.UTC().Format(checkTime))
	return len(ids), err
}
