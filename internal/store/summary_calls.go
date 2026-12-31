package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// summaryCallSchema remembers each try to summarize a turn by itself.
const summaryCallSchema = `
CREATE TABLE IF NOT EXISTS summary_calls (
	called_at TEXT NOT NULL,
	turn_id   TEXT NOT NULL,
	result    TEXT NOT NULL,
	cost      REAL NOT NULL DEFAULT 0,
	note      TEXT NOT NULL DEFAULT '',
	session   TEXT NOT NULL DEFAULT '',
	answer    TEXT NOT NULL DEFAULT '',
	summary   TEXT NOT NULL DEFAULT '',
	tags      TEXT NOT NULL DEFAULT '[]',
	seen      TEXT NOT NULL DEFAULT '',
	asked     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_summary_calls_turn ON summary_calls(turn_id);
CREATE INDEX IF NOT EXISTS idx_summary_calls_at ON summary_calls(called_at);
`

// addSummaryTexts adds what a summary was made from to a database that had the first form of the
// table. The summaries from before do not have it, so they are only made again when somebody asks
// for it.
func addSummaryTexts(db *sql.DB) error {
	var all []error
	for column, kind := range map[string]string{
		"session": "TEXT NOT NULL DEFAULT ''", "answer": "TEXT NOT NULL DEFAULT ''", "summary": "TEXT NOT NULL DEFAULT ''",
		"tags": "TEXT NOT NULL DEFAULT '[]'", "seen": "TEXT NOT NULL DEFAULT ''",
		"asked": "INTEGER NOT NULL DEFAULT 0",
	} {
		all = append(all, addColumn(db, "summary_calls", column, kind))
	}
	return errors.Join(all...)
}

// The results of a try.
const (
	SummaryMade    = "made"
	SummaryFailed  = "failed"      // no usable answer; tried again later, a few times
	SummaryRefused = "refused"     // the model itself has a problem; the turn goes on waiting
	SummaryStopped = "stopped"     // you stopped it, so it is not tried again
	SummaryNoText  = "no text"     // nothing to summarize, until the turn changes
	SummarySame    = "same answer" // another turn has a summary of this answer, until the turn changes
	SummaryByHand  = "by hand"     // somebody asked for the summary; Mabuchii does not replace it
)

// SummaryCall is one try to summarize a turn.
type SummaryCall struct {
	TurnID, Result, Note string
	Cost                 float64
	Session, Answer      string   // the conversation, and a mark of the answer that was summarized
	Summary              string   // what was written
	Tags                 []string // the tags that came with it, without those that were there
	EverTags             []string // LastSummary: the tags of all summaries of the turn, and those that somebody took off
	Asked                bool     // somebody asked to make it again
	At                   time.Time
}

const (
	summaryTries    = 3
	summaryTryAgain = 10 * time.Minute
)

// lastSummaries is the last summary that Mabuchii made of each turn, when somebody asked for one the
// last time, how many Mabuchii made since then, and how often it failed since the last one.
const lastSummaries = `SELECT m.turn_id, m.id, m.seen, m.summary, m.answer, m.asked_at, m.n, SUM(f.result='failed') AS failed, MAX(f.called_at) AS failed_at FROM (
		SELECT turn_id, seen, summary, answer, id, nth, MAX(CASE WHEN asked THEN called_at END) OVER whole AS asked_at,
			SUM(id>=asked_id) OVER whole AS n
		FROM (SELECT turn_id, seen, summary, answer, called_at, asked, rowid AS id,
			COALESCE(MAX(CASE WHEN asked THEN rowid END) OVER (PARTITION BY turn_id), 0) AS asked_id,
			ROW_NUMBER() OVER (PARTITION BY turn_id ORDER BY rowid DESC) AS nth FROM summary_calls WHERE result='made')
		WINDOW whole AS (PARTITION BY turn_id)) m
	LEFT JOIN summary_calls f ON f.turn_id=m.turn_id AND f.rowid>m.id AND f.result='failed'
	WHERE m.nth=1 GROUP BY m.turn_id`

// TurnsToSummarize lists whole turns that were made since then and have no summary. Whether such
// a turn is over is for domain.TurnIsOver. Those that were tried least come first, then the
// oldest.
func (s *Store) TurnsToSummarize(ctx context.Context, since, now time.Time, limit int) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT r.id FROM records r LEFT JOIN (
			SELECT turn_id, COUNT(*) AS tries, SUM(result IN ('made','stopped','by hand')) AS made, SUM(result='failed') AS failed,
				MAX(CASE result WHEN 'failed' THEN called_at END) AS failed_at, MAX(CASE WHEN result IN ('no text','same answer') THEN called_at END) AS empty_at
			FROM summary_calls GROUP BY turn_id) c ON c.turn_id=r.id
		WHERE r.kind='turn' AND r.updated_at>=?1 AND r.created_at>=?1
			AND json_extract(r.props_json,'$.textState')='whole' AND COALESCE(TRIM(json_extract(r.props_json,'$.summary')),'')=''
			AND COALESCE(json_extract(r.props_json,'$.archived'),0)=0
			AND COALESCE(json_extract(r.props_json,'$.turnPhase'),'')<>'update'
			AND (c.turn_id IS NULL OR c.made=0 AND c.failed<?2 AND COALESCE(c.failed_at,'')<?3 AND COALESCE(c.empty_at,'')<r.updated_at)
		ORDER BY COALESCE(c.tries,0), r.created_at, r.id LIMIT ?4`,
		since.UTC().Format(time.RFC3339Nano), summaryTries, now.Add(-summaryTryAgain).UTC().Format(checkTime), limit)
	if err != nil {
		return nil, err
	}
	return s.turnsByID(ctx, ids)
}

// TurnsToSummarizeAgain lists whole turns that changed after Mabuchii made their summary, and
// still have that summary. One that somebody wrote, or stopped, is not in the list. No summary is
// made again more than most times; that count begins anew when somebody asks for it.
func (s *Store) TurnsToSummarizeAgain(ctx context.Context, since, now time.Time, most, limit int) ([]domain.Record, error) {
	ids, err := s.recordIDs(ctx, `SELECT r.id FROM (`+lastSummaries+`) l JOIN records r ON r.kind='turn' AND r.id=l.turn_id
		WHERE (r.created_at>=?1 OR l.asked_at>=?1) AND r.updated_at>l.seen AND l.answer<>'' AND l.n<=?2
			AND json_extract(r.props_json,'$.textState')='whole' AND TRIM(json_extract(r.props_json,'$.summary'))=TRIM(l.summary)
			AND COALESCE(json_extract(r.props_json,'$.archived'),0)=0
			AND COALESCE(json_extract(r.props_json,'$.turnPhase'),'')<>'update'
			AND COALESCE(l.failed,0)<?3 AND COALESCE(l.failed_at,'')<?4
			AND NOT EXISTS (SELECT 1 FROM summary_calls h WHERE h.turn_id=r.id AND h.rowid>l.id AND h.result IN ('by hand','stopped'))
		ORDER BY r.updated_at, r.id LIMIT ?5`,
		since.UTC().Format(time.RFC3339Nano), most, summaryTries, now.Add(-summaryTryAgain).UTC().Format(checkTime), limit)
	if err != nil {
		return nil, err
	}
	return s.turnsByID(ctx, ids)
}

// LastSummary is the last summary that Mabuchii made of a turn. Without one only EverTags has something.
func (s *Store) LastSummary(ctx context.Context, turnID string) (SummaryCall, error) {
	out := SummaryCall{}
	var ever []string
	err := s.eachRow(ctx, `SELECT turn_id, result, session, answer, summary, tags FROM summary_calls WHERE turn_id=? AND result='made' ORDER BY rowid`, func(rows *sql.Rows) error {
		var tags string
		out = SummaryCall{}
		if err := rows.Scan(&out.TurnID, &out.Result, &out.Session, &out.Answer, &out.Summary, &tags); err != nil {
			return err
		}
		err := json.Unmarshal([]byte(tags), &out.Tags)
		ever = append(ever, out.Tags...)
		return err
	}, turnID)
	if err != nil {
		return out, err
	}
	changes, err := s.summaryChanges(ctx, turnID)
	out.EverTags = append(ever, changes.takenOff()...)
	return out, err
}

// AnswerHasSummary reports whether another turn has a summary of this very answer: it is at the
// same place of the conversation, or, when a place is not known, it answers the same prompt.
// Two answers can have the same words.
func (s *Store) AnswerHasSummary(ctx context.Context, turn domain.Record, answer string) (bool, error) {
	session := turn.StringProp("sessionId")
	if session == "" || answer == "" {
		return false, nil
	}
	ids, err := s.recordIDs(ctx, `SELECT o.id FROM summary_calls c JOIN records o ON o.kind='turn' AND o.id=c.turn_id
		WHERE c.session=?1 AND c.answer=?2 AND c.turn_id<>?3 AND c.result='made'
			AND CASE WHEN ?4<>'' AND COALESCE(json_extract(o.props_json,'$.promptId'),'')<>'' THEN json_extract(o.props_json,'$.promptId')=?4
				ELSE TRIM(json_extract(o.props_json,'$.prompt'))=TRIM(?5) END LIMIT 1`,
		session, answer, turn.ID, turn.StringProp("promptId"), turn.StringProp("prompt"))
	return len(ids) > 0, err
}

// SummaryFits notes that the last summary of a turn is right for the turn as it is now.
func (s *Store) SummaryFits(ctx context.Context, turn domain.Record) error {
	_, err := s.execMessage(ctx, `UPDATE summary_calls SET seen=? WHERE rowid=(SELECT MAX(rowid) FROM summary_calls WHERE turn_id=? AND result='made')`,
		turn.UpdatedAt.UTC().Format(time.RFC3339Nano), turn.ID)
	return err
}

// SaveSummaryCall keeps how a try went, and its price in dollars. When that was the last try, nobody
// waits for this turn any more.
func (s *Store) SaveSummaryCall(ctx context.Context, c SummaryCall) error {
	tags, err := json.Marshal(append([]string{}, c.Tags...))
	if err != nil {
		return err
	}
	at := c.At.UTC().Format(checkTime)
	_, err = s.execMessage(ctx, `INSERT INTO summary_calls(called_at, turn_id, result, cost, note, session, answer, summary, tags, seen, asked) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		at, c.TurnID, c.Result, c.Cost, c.Note, c.Session, c.Answer, c.Summary, string(tags), at, c.Asked)
	if err != nil {
		return err
	}
	return s.endSummaryAsk(ctx, c.TurnID, c.Result)
}

// SummaryCallsSince counts the tries that asked a model, or would have.
func (s *Store) SummaryCallsSince(ctx context.Context, since time.Time) (int, error) {
	at, err := s.SummaryCallTimes(ctx, since)
	return len(at), err
}

// SummaryCallTimes is when those tries were, the first one first.
func (s *Store) SummaryCallTimes(ctx context.Context, since time.Time) ([]time.Time, error) {
	var out []time.Time
	err := s.eachRow(ctx, `SELECT called_at FROM summary_calls WHERE result NOT IN ('no text','same answer','by hand') AND called_at>=? ORDER BY called_at`, func(rows *sql.Rows) error {
		var text string
		if err := rows.Scan(&text); err != nil {
			return err
		}
		at, err := time.Parse(checkTime, text)
		out = append(out, at)
		return err
	}, since.UTC().Format(checkTime))
	return out, err
}
