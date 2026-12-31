package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// byHandWithin is the most time between a summary that somebody asked for and the note of it.
const byHandWithin = 5 * time.Second

// summaryChange is one step in the history of a turn that changed its summary or its tags.
type summaryChange struct {
	at                  time.Time
	automatic           bool // Mabuchii did it by itself
	summaryWas, summary string
	tagsWere, tags      []string
}

// newSummaryChange reads the values as the history has them.
func newSummaryChange(at time.Time, automatic, summaryWas, summary, tagsWere, tags any) summaryChange {
	was := domain.Record{Props: map[string]any{"summary": summaryWas, "tags": tagsWere}}
	now := domain.Record{Props: map[string]any{"summary": summary, "tags": tags}}
	return summaryChange{
		at: at, automatic: domain.Truthy(automatic),
		summaryWas: strings.TrimSpace(was.StringProp("summary")), summary: strings.TrimSpace(now.StringProp("summary")),
		tagsWere: was.Tags(), tags: now.Tags(),
	}
}

func (c summaryChange) text() string { return c.summary }
func (c summaryChange) wrote() bool  { return c.summary != c.summaryWas }

// matters is false for a step that left both as they were.
func (c summaryChange) matters() bool { return c.wrote() || !slices.Equal(c.tagsWere, c.tags) }

// mabuchiiSince reports whether Mabuchii did this by itself, and not before then.
func (c summaryChange) mabuchiiSince(then time.Time) bool { return c.automatic && !c.at.Before(then) }

// longBefore is how much earlier than then this was.
func (c summaryChange) longBefore(then time.Time) time.Duration { return then.Sub(c.at) }

// takenOff are the tags that somebody removed in this step.
func (c summaryChange) takenOff() []string {
	if c.automatic {
		return nil
	}
	return tagsWithout(c.tagsWere, c.tags)
}

// put are the tags that this step added.
func (c summaryChange) put() []string { return tagsWithout(c.tags, c.tagsWere) }

func tagsWithout(tags, without []string) []string {
	return slices.DeleteFunc(slices.Clone(tags), func(tag string) bool { return domain.HasTagName(without, tag) })
}

type summaryChanges []summaryChange

// takenOff are the tags that somebody removed, and not Mabuchii by itself.
func (c summaryChanges) takenOff() []string {
	var out []string
	for _, step := range c {
		out = append(out, step.takenOff()...)
	}
	return out
}

// madeBy finds the summary that a call wrote, and the tags that came with it.
func (c summaryChanges) madeBy(call time.Time) (summary string, tags []string) {
	for _, step := range c {
		switch {
		case !step.mabuchiiSince(call):
		case step.wrote() && summary != "":
			return summary, tags // the next one
		case step.wrote():
			summary = step.text()
			tags = append(tags, step.put()...)
		case summary != "":
			tags = append(tags, step.put()...)
		}
	}
	return summary, tags
}

// writtenBefore is the last summary that was written shortly before then.
func (c summaryChanges) writtenBefore(at time.Time) string {
	for _, step := range slices.Backward(c) {
		if before := step.longBefore(at); step.wrote() && before > -time.Millisecond { // the note has no smaller parts
			if before < byHandWithin {
				return step.text()
			}
			break
		}
	}
	return ""
}

func (s *Store) summaryChanges(ctx context.Context, turnID string) (summaryChanges, error) {
	var out summaryChanges
	err := s.eachRow(ctx, `SELECT ts, json_extract(payload_json, '$.automatic', '$.before.props.summary', '$.after.props.summary', '$.before.props.tags', '$.after.props.tags')
		FROM events WHERE ref_kind='turn' AND ref_id=? AND kind='record.updated' ORDER BY seq`, func(rows *sql.Rows) error {
		var ts, raw string
		if err := rows.Scan(&ts, &raw); err != nil {
			return err
		}
		values := make([]any, 5)
		if err := json.Unmarshal([]byte(raw), &values); err != nil {
			return err
		}
		at, err := time.Parse(time.RFC3339Nano, ts)
		if step := newSummaryChange(at, values[0], values[1], values[2], values[3], values[4]); step.matters() {
			out = append(out, step)
		}
		return err
	}, turnID)
	return out, err
}

// FillLastSummary writes down which text and tags the last summary of a turn had, when it was made
// before Mabuchii kept them. The history of the turn has both.
func (s *Store) FillLastSummary(ctx context.Context, turnID string) error {
	var made time.Time
	err := s.eachRow(ctx, `SELECT called_at FROM summary_calls WHERE turn_id=? AND result='made' ORDER BY rowid DESC LIMIT 1`, func(rows *sql.Rows) (err error) {
		var at string
		if err = rows.Scan(&at); err == nil {
			made, err = time.Parse(checkTime, at)
		}
		return err
	}, turnID)
	if err != nil || made.IsZero() {
		return err
	}
	changes, err := s.summaryChanges(ctx, turnID)
	if err != nil {
		return err
	}
	summary, tags := changes.madeBy(made)
	list, err := json.Marshal(append([]string{}, tags...))
	if err != nil || summary == "" {
		return err
	}
	_, err = s.execMessage(ctx, `UPDATE summary_calls SET summary=?1, tags=?2 WHERE summary='' AND rowid=(SELECT MAX(rowid) FROM summary_calls WHERE turn_id=?3 AND result='made')`,
		summary, string(list), turnID)
	return err
}

// MabuchiiWrote reports whether a summary of a turn is one that Mabuchii made, by itself or because
// somebody asked, and that nobody edited. One that was taken back from the history counts too.
func (s *Store) MabuchiiWrote(ctx context.Context, turnID, summary string) (bool, error) {
	changes, err := s.summaryChanges(ctx, turnID)
	if err != nil {
		return false, err
	}
	summary = strings.TrimSpace(summary)
	for _, step := range changes {
		if step.mabuchiiSince(time.Time{}) && step.wrote() && step.text() == summary {
			return true, nil
		}
	}
	found := false
	err = s.eachRow(ctx, `SELECT result, called_at, summary FROM summary_calls WHERE turn_id=? AND result IN ('made','by hand')`, func(rows *sql.Rows) error {
		var result, at, text string
		if err := rows.Scan(&result, &at, &text); err != nil {
			return err
		}
		if result == SummaryByHand {
			noted, err := time.Parse(checkTime, at)
			if err != nil {
				return err
			}
			text = changes.writtenBefore(noted)
		}
		found = found || strings.TrimSpace(text) == summary
		return nil
	}, turnID)
	return found, err
}
