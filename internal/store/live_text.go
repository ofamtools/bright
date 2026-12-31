package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// While an agent writes an answer, the turn is saved again and again with a little more of it. The
// history gets none of these forms, only a signal for other processes, and one entry when the turn
// is finished: from the last text that it knows to the whole one. So each entry begins where the one
// before ended, and what was undone or compared before still can be.

// liveOutputProps are properties that change many times while a program is at work or somebody
// types. Mabuchii does not write each of them yet; a mark says it before the first one does.
func liveOutputProps() map[string][]map[string]any {
	as := func(kind domain.PropertyType, names ...string) (specs []map[string]any) {
		for _, name := range names {
			specs = append(specs, map[string]any{"name": name, "type": string(kind)})
		}
		return specs
	}
	return map[string][]map[string]any{
		"draft": slices.Concat(as(domain.PropString, "title"), as(domain.PropText, "text", "body", "prompt"), as(domain.PropInt, "cursor"), as(domain.PropJSON, "history")),
		"run":   slices.Concat(as(domain.PropJSON, "steps", "stepOutputs"), as(domain.PropText, "output", "log", "logs", "lastOutput"), as(domain.PropString, "progress")),
		"pane":  slices.Concat(as(domain.PropInt, "pid", "cols", "rows"), as(domain.PropString, "runStatusSince")),
		"turn":  slices.Concat(as(domain.PropText, "stream", "partialResponse", "lastOutput"), as(domain.PropString, "heartbeatAt"), as(domain.PropInt, "tokens", "durationMs"), as(domain.PropString, "cost")),
	}
}

// stillWritten is true while an agent works on the record.
func stillWritten(rec domain.Record) bool { return rec.StringProp("status") == "working" }

// growing are the properties whose finished values alone matter, or none when all is kept.
func (r historyRule) growing() []string {
	if r.all {
		return nil
	}
	return r.schema.Finished()
}

// updateEntry is historyRule.entry for one saved change. It leaves out a text that is still being
// written, and has the whole of it when that ends.
func updateEntry(ctx context.Context, db querier, rule historyRule, before, after domain.Record, changed []string) (map[string]any, error) {
	texts := rule.growing()
	if len(texts) == 0 || !stillWritten(before) || before.Ref() != after.Ref() {
		return rule.entry(before, after, changed), nil
	}
	changed = slices.DeleteFunc(slices.Clone(changed), func(prop string) bool { return slices.Contains(texts, prop) })
	if stillWritten(after) {
		return rule.entry(before, after, changed), nil
	}
	known := before.Clone()
	for _, prop := range texts {
		was, err := lastInHistory(ctx, db, before.Ref(), prop)
		if err != nil {
			return nil, err
		}
		if was == nil {
			delete(known.Props, prop)
		} else {
			known.Props[prop] = was
		}
		if !canonicalEqual(was, after.Props[prop]) {
			changed = append(changed, prop)
		}
	}
	slices.Sort(changed)
	return rule.entry(known, after, changed), nil
}

// lastInHistory is the value that the newest entry about a property gave it, or nil.
func lastInHistory(ctx context.Context, db querier, ref domain.Ref, prop string) (any, error) {
	path := `."` + prop + `"`
	var value any
	err := db.QueryRowContext(ctx, `SELECT json_extract(payload_json, '$.after.props' || ?1) FROM events
		WHERE ref_kind=?2 AND ref_id=?3 AND kind IN ('record.created', 'record.updated')
			AND (json_type(payload_json, '$.after.props' || ?1) IS NOT NULL OR json_type(payload_json, '$.before.props' || ?1) IS NOT NULL)
		ORDER BY seq DESC LIMIT 1`, path, ref.Kind, ref.ID).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return value, err
}
