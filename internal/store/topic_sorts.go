package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// topicSortSchema remembers which turns were sorted by topic, so each is sorted once, and
// which calls that took. Without a row a turn waits if it is new, and is left alone if it is
// older than the sorting.
const topicSortSchema = `
CREATE TABLE IF NOT EXISTS topic_sorts (
	turn_id   TEXT PRIMARY KEY,
	state     TEXT NOT NULL,
	tries     INTEGER NOT NULL DEFAULT 0,
	note      TEXT NOT NULL DEFAULT '',
	sorted_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS topic_calls (
	called_at TEXT NOT NULL,
	turns     INTEGER NOT NULL,
	cost      REAL NOT NULL,
	note      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_topic_calls_at ON topic_calls(called_at);
`

// The states of a turn in the sorting.
const (
	TopicSortAsked  = "asked"  // you asked for it, also when it is old
	TopicSortDone   = "done"   // it was sorted, or there was nothing to sort
	TopicSortFailed = "failed" // the model gave no usable answer; note says why
)

const (
	topicTries    = 3
	topicTryAgain = 10 * time.Minute
)

// TurnsToSort lists the turns that wait for their topics, the oldest first: those that you
// asked for, and those made since then. A failed one is tried again after a while.
// Unfinished turns (as in domain.TurnIsOver), later turns on the same pane behind one, and archived
// turns are excluded so open or stuck panes cannot fill the query limit and starve other panes.
// An archived turn that you asked for is listed, so that the sorter can mark it as done.
func (s *Store) TurnsToSort(ctx context.Context, since, now time.Time, limit int) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `WITH cand AS (
			SELECT r.id AS id, r.created_at AS at,
				COALESCE(json_extract(r.props_json,'$.paneId'),'') AS pane,
				CASE
					WHEN COALESCE(json_extract(r.props_json,'$.textState'),'')='open' THEN 1
					WHEN COALESCE(json_extract(r.props_json,'$.textState'),'')='whole' AND COALESCE(json_extract(r.props_json,'$.hookOpen'),0)=1 THEN 1
					WHEN COALESCE(json_extract(r.props_json,'$.textState'),'')<>'whole' AND COALESCE(json_extract(r.props_json,'$.status'),'') IN ('working','running','queued','needs_input') THEN 1
					ELSE 0
				END AS waiting
			FROM records r LEFT JOIN topic_sorts t ON t.turn_id=r.id
			WHERE r.kind='turn' AND r.updated_at>=?1 AND r.created_at>=?1
				AND COALESCE(json_extract(r.props_json,'$.archived'),0)=0
				AND COALESCE(json_extract(r.props_json,'$.turnPhase'),'')<>'update'
				AND (t.turn_id IS NULL OR t.state='failed' AND t.tries<?2 AND t.sorted_at<?3)
		),
		blocked AS (
			SELECT pane, MIN(at) AS first_at FROM cand WHERE waiting=1 AND pane<>'' GROUP BY pane
		)
		SELECT id FROM (
			SELECT c.id AS id, c.at AS at FROM cand c LEFT JOIN blocked b ON b.pane=c.pane
				WHERE c.waiting=0 AND (b.pane IS NULL OR c.at<b.first_at)
			UNION SELECT r.id, r.created_at FROM topic_sorts t JOIN records r ON r.kind='turn' AND r.id=t.turn_id
				WHERE t.state='asked' AND COALESCE(json_extract(r.props_json,'$.textState'),'')<>'open')
		ORDER BY at, id LIMIT ?4`, since.UTC().Format(time.RFC3339Nano), topicTries, now.Add(-topicTryAgain).UTC().Format(checkTime), limit)
	if err != nil {
		return nil, err
	}
	return s.turnsByID(ctx, ids)
}

// TurnsNotSorted lists the newest turns that were never sorted nor asked for, the oldest first.
func (s *Store) TurnsNotSorted(ctx context.Context, since time.Time, limit int) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT id FROM (SELECT r.id AS id, r.created_at AS at FROM records r LEFT JOIN topic_sorts t ON t.turn_id=r.id
		WHERE r.kind='turn' AND r.created_at>=? AND COALESCE(json_extract(r.props_json,'$.turnPhase'),'')<>'update' AND (t.turn_id IS NULL OR t.state='failed') ORDER BY r.created_at DESC LIMIT ?) ORDER BY at, id`,
		since.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, err
	}
	return s.turnsByID(ctx, ids)
}

func (s *Store) turnsByID(ctx context.Context, ids []string) ([]domain.Record, error) {
	out := make([]domain.Record, 0, len(ids))
	for _, id := range ids {
		rec, err := s.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// SaveTopicSort says how the sorting of a turn went, or that you asked for it.
func (s *Store) SaveTopicSort(ctx context.Context, turnID, state, note string, now time.Time) error {
	_, err := s.execMessage(ctx, `INSERT INTO topic_sorts(turn_id, state, tries, note, sorted_at) VALUES(?1,?2,?2='failed',?3,?4)
		ON CONFLICT(turn_id) DO UPDATE SET state=?2, note=?3, sorted_at=?4, tries=CASE ?2 WHEN 'failed' THEN tries+1 ELSE 0 END`,
		turnID, state, note, now.UTC().Format(checkTime))
	return err
}

// DropAskedTopicSorts takes back what you asked for and was not sorted yet.
func (s *Store) DropAskedTopicSorts(ctx context.Context) (int, error) {
	n, err := s.execMessage(ctx, `DELETE FROM topic_sorts WHERE state='asked'`)
	return int(n), err
}

// SaveTopicCall counts one model call, with its price in dollars and what went wrong.
func (s *Store) SaveTopicCall(ctx context.Context, turns int, cost float64, note string, now time.Time) error {
	_, err := s.execMessage(ctx, `INSERT INTO topic_calls(called_at, turns, cost, note) VALUES(?,?,?,?)`, now.UTC().Format(checkTime), turns, cost, note)
	return err
}

// TopicCalls sums up the model calls since then. LastNote is why the last one failed, or empty.
type TopicCalls struct {
	Calls    int     `json:"calls"`
	Turns    int     `json:"exchanges"`
	Cost     float64 `json:"dollars"`
	LastNote string  `json:"lastProblem,omitempty"`
}

func (s *Store) TopicCallsSince(ctx context.Context, since time.Time) (TopicCalls, error) {
	var out TopicCalls
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	var note sql.NullString
	err = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(turns),0), COALESCE(SUM(cost),0), (SELECT note FROM topic_calls ORDER BY rowid DESC LIMIT 1) FROM topic_calls WHERE called_at>=?`,
		since.UTC().Format(checkTime)).Scan(&out.Calls, &out.Turns, &out.Cost, &note)
	out.LastNote = note.String
	return out, err
}

// CountAskedTopicSorts is how many turns wait because you asked for them.
func (s *Store) CountAskedTopicSorts(ctx context.Context) (int, error) {
	ids, err := s.recordIDs(ctx, `SELECT turn_id FROM topic_sorts WHERE state='asked'`)
	return len(ids), err
}

// TopicsTakenOff lists the topics that were unlinked from a turn, but not by Mabuchii itself.
func (s *Store) TopicsTakenOff(ctx context.Context, turnID string) ([]string, error) {
	return s.recordIDs(ctx, `SELECT DISTINCT json_extract(payload_json,'$.to.id') FROM events WHERE ref_kind='turn' AND ref_id=? AND kind='relation.deleted'
		AND json_extract(payload_json,'$.to.kind')='topic' AND json_extract(payload_json,'$.automatic') IS NULL`, turnID)
}

// DeletedTopicNames lists the titles of the topics that were deleted.
func (s *Store) DeletedTopicNames(ctx context.Context) ([]string, error) {
	return s.recordIDs(ctx, `SELECT DISTINCT json_extract(payload_json,'$.before.props.title') FROM events WHERE ref_kind='topic' AND kind='record.deleted'`)
}
