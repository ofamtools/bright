package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// KeepAllHistorySetting keeps history rows also for properties of which only the latest value counts.
const KeepAllHistorySetting = "history.keep_all"

// EventRetentionDaysSetting removes history events older than this many days (0 keeps forever).
const EventRetentionDaysSetting = "history.event_retention_days"

// RedactSecretsSetting redacts likely secrets before persisting turn/pane text.
const RedactSecretsSetting = "privacy.redact_persisted_secrets"

// EventPruneBatchLimit is the maximum number of expired event rows removed in a single tidy pass.
const EventPruneBatchLimit = 500

const (
	defaultEventRetentionDays = 30
	incrementalVacuumPages    = 200
)

// journalLimit is the size that SQLite cuts the write-ahead file back to when it starts it anew.
const journalLimit = 16 << 20

// signalSchema tells other processes about changes that leave no history row. A record has one
// row, which moves to a new seq each time, so the table does not grow with the changes.
const signalSchema = `
CREATE TABLE IF NOT EXISTS record_signals (
	seq      INTEGER PRIMARY KEY AUTOINCREMENT,
	ref_kind TEXT NOT NULL,
	ref_id   TEXT NOT NULL,
	UNIQUE (ref_kind, ref_id)
);
`

// changedProps names the properties that differ between two stored forms of a record. A null
// counts as absent, as it does in the history.
func changedProps(before, after string) ([]string, error) {
	var old, now map[string]json.RawMessage
	if err := json.Unmarshal([]byte(before), &old); err != nil {
		return nil, fmt.Errorf("compare properties: %w", err)
	}
	if err := json.Unmarshal([]byte(after), &now); err != nil {
		return nil, fmt.Errorf("compare properties: %w", err)
	}
	return changedValues(old, now), nil
}

func changedValues(old, now map[string]json.RawMessage) []string {
	var changed []string
	for name, value := range now {
		if !sameJSON(old[name], value) {
			changed = append(changed, name)
		}
	}
	for name, value := range old {
		if _, still := now[name]; !still && !sameJSON(value, nil) {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed
}

// sameJSON compares two JSON values, whatever the order of their keys. Numbers are compared as
// written, so that large ones do not lose digits.
func sameJSON(a, b json.RawMessage) bool {
	return bytes.Equal(a, b) || bytes.Equal(plainJSON(a), plainJSON(b))
}

func plainJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("null")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

// historyRule says which properties of a kind the history keeps. The noun says it of each of
// its properties; the setting can overrule it.
type historyRule struct {
	schema domain.NounSchema
	all    bool
}

// historyRuleLocked reads the rule. Call it before a transaction starts: there is one connection.
func (s *Store) historyRuleLocked(ctx context.Context, kind string) historyRule {
	var schema domain.NounSchema
	if rec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, rec)
	}
	setting, err := s.getLocked(ctx, domain.Ref{Kind: "setting", ID: KeepAllHistorySetting})
	return historyRule{schema: schema, all: err == nil && setting.BoolProp("value")}
}

func (r historyRule) noun() domain.NounSchema { return r.schema }

func (r historyRule) keeps(prop string) bool { return r.all || !r.schema.LatestOnly(prop) }

// entry is what the history gets for a change of these properties, or nil when it keeps none
// of them. Normal updates store only the changed kept properties (compact diff) instead of
// cloning the full record twice, while renames/kind changes store the full kept snapshots.
func (r historyRule) entry(before, after domain.Record, changed []string) map[string]any {
	if before.Ref() != after.Ref() || !before.CreatedAt.Equal(after.CreatedAt) {
		return map[string]any{"before": r.kept(before), "after": r.kept(after)}
	}
	var keptChanged []string
	for _, prop := range changed {
		if r.keeps(prop) {
			keptChanged = append(keptChanged, prop)
		}
	}
	if len(keptChanged) == 0 {
		return nil
	}
	return map[string]any{
		"compact": true,
		"before":  compactRecord(before, keptChanged),
		"after":   compactRecord(after, keptChanged),
	}
}

func compactRecord(rec domain.Record, props []string) domain.Record {
	out := domain.Record{
		ID:        rec.ID,
		Kind:      rec.Kind,
		Props:     make(map[string]any, len(props)),
		CreatedAt: rec.CreatedAt,
		UpdatedAt: rec.UpdatedAt,
		Epoch:     rec.Epoch,
	}
	for _, prop := range props {
		if v, ok := rec.Props[prop]; ok {
			out.Props[prop] = v
		}
	}
	return out
}

func (r historyRule) kept(rec domain.Record) domain.Record {
	out := rec.Clone()
	for prop := range rec.Props {
		if !r.keeps(prop) {
			delete(out.Props, prop)
		}
	}
	return out
}

// tightenDBPerms restricts file-backed SQLite database files to owner-only (0600).
func tightenDBPerms(path string) {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return
	}
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(f, 0o600)
	}
}

func (s *Store) redactSecretsEnabledLocked(ctx context.Context) bool {
	rec, err := s.getLocked(ctx, domain.Ref{Kind: "setting", ID: RedactSecretsSetting})
	if err != nil || rec.Props["value"] == nil {
		return true
	}
	return rec.BoolProp("value")
}

// redactPropsLocked applies domain.HideLikelySecrets to high-risk persisted text fields
// (turn.prompt, turn.response, pane.lastOutput) unless privacy.redact_persisted_secrets is off.
func (s *Store) redactPropsLocked(ctx context.Context, kind string, props map[string]any) {
	var keys []string
	switch kind {
	case "turn":
		keys = []string{"prompt", "response"}
	case "pane":
		keys = []string{"lastOutput"}
	default:
		return
	}
	hasAny := false
	for _, k := range keys {
		if v, ok := props[k].(string); ok && v != "" {
			hasAny = true
			break
		}
	}
	if !hasAny || !s.redactSecretsEnabledLocked(ctx) {
		return
	}
	for _, k := range keys {
		if v, ok := props[k].(string); ok && v != "" {
			props[k] = domain.HideLikelySecrets(v)
		}
	}
}

// TidyEvents prunes expired history events older than history.event_retention_days
// (default 30; 0 keeps forever) in a bounded batch and runs bounded incremental vacuum.
func (s *Store) TidyEvents(ctx context.Context, now time.Time) (int64, error) {
	days := defaultEventRetentionDays
	keepAll := false
	if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: KeepAllHistorySetting}); err == nil {
		keepAll = rec.BoolProp("value")
	}
	if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: EventRetentionDaysSetting}); err == nil && rec.Props["value"] != nil {
		days = rec.IntProp("value")
	}

	var pruned int64
	if !keepAll && days > 0 {
		upTo, err := s.lastEntryBefore(ctx, now.UTC().AddDate(0, 0, -days))
		if err != nil {
			return 0, err
		}
		if upTo > 0 {
			s.mu.Lock()
			db, err := s.openDBLocked()
			if err != nil {
				s.mu.Unlock()
				return 0, err
			}
			res, derr := db.ExecContext(ctx, `
DELETE FROM events WHERE seq IN (
	SELECT seq FROM events
	WHERE seq <= ?
	  AND seq NOT IN (
		SELECT u.event_seq FROM undo_nodes u
		JOIN undo_state st ON st.id = 1 AND st.current_node_id = u.id
	  )
	ORDER BY seq ASC
	LIMIT ?
)`, upTo, EventPruneBatchLimit)
			s.mu.Unlock()
			if derr != nil {
				return 0, derr
			}
			pruned, _ = res.RowsAffected()
		}
	}

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return pruned, err
	}
	_, verr := db.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d);`, incrementalVacuumPages))
	s.mu.Unlock()
	if verr != nil {
		return pruned, verr
	}
	return pruned, nil
}

// logUpdateTx writes the history row of an update or, when there is nothing to keep, the
// signal that other processes look for.
func (s *Store) logUpdateTx(ctx context.Context, tx *sql.Tx, before, after domain.Record, entry map[string]any) (domain.Event, error) {
	changed := after.Ref()
	if before.Ref() != changed { // the old name went, and the relations of others have the new one
		changed = anyRecord
		if entry != nil {
			logTouches(entry, []touch{replaced(before.Ref()), replaced(after.Ref())})
		}
	}
	if entry != nil {
		return s.appendEventTx(ctx, tx, "record.updated", after.Ref(), entry)
	}
	if err := s.signalTx(ctx, tx, changed); err != nil {
		return domain.Event{}, err
	}
	payload := map[string]any{"before": before, "after": after}
	markAutomatic(ctx, payload)
	return domain.Event{Timestamp: time.Now().UTC(), Kind: "record.updated", Ref: after.Ref(), Payload: payload}, nil
}

// signalTx tells other processes that a record changed, or all of them for anyRecord.
func (s *Store) signalTx(ctx context.Context, tx *sql.Tx, ref domain.Ref) error {
	res, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO record_signals(ref_kind, ref_id) VALUES(?, ?)`, ref.Kind, ref.ID)
	if err != nil {
		return err
	}
	seq, err := res.LastInsertId()
	if err == nil {
		s.outside.stageSignal(tx, seq)
	}
	return err
}

// sameRelation reports whether the relation is there already with the same data, and since when.
func sameRelation(ctx context.Context, db *sql.DB, from domain.Ref, edge string, to domain.Ref, meta string) (time.Time, bool) {
	var have, made string
	err := db.QueryRowContext(ctx,
		`SELECT meta_json, created_at FROM relations WHERE from_kind=? AND from_id=? AND edge=? AND to_kind=? AND to_id=?`,
		from.Kind, from.ID, edge, to.Kind, to.ID,
	).Scan(&have, &made)
	if err != nil || !sameJSON(json.RawMessage(have), json.RawMessage(meta)) {
		return time.Time{}, false
	}
	at, _ := time.Parse(time.RFC3339Nano, made)
	return at, true
}

func historySettings() map[string]map[string]any {
	return map[string]map[string]any{
		KeepAllHistorySetting: {
			"title": "Keep Every Change in the History", "value": false, "valueType": "bool", "category": "system",
			"description": "For debugging. On: the history also keeps what only matters now, such as a pane that goes running and idle, and the output of a pipeline step. The database then grows fast. Old steps are not removed either.",
		},
		domain.HistoryStepsSetting: {
			"title": "Remove Old Steps from the History", "value": true, "valueType": "bool", "category": "system",
			"description": "While an agent writes an answer, the history keeps many unfinished forms of it. Bright removes the old ones in small pieces, after you saw on the System page what would go and said yes once. The first entry, the last one and every finished answer stay. Off: nothing is removed.",
		},
		domain.HistoryStepDaysSetting: {
			"title": "Remove Steps Older Than Days", "value": 4, "valueType": "int", "category": "system",
			"description": "Steps in between stay in the history for this many days. After a change Bright asks for your yes again. 0: nothing is removed.",
		},
	}
}

// latestOnlyProps are the properties of which the history keeps nothing at first: what a pane, a
// turn, a run or a timer looks like now. Bright writes them itself, often many times a minute.
func latestOnlyProps() map[string][]map[string]any {
	state := func(name string, kind domain.PropertyType) map[string]any {
		return map[string]any{"name": name, "type": string(kind)}
	}
	return map[string][]map[string]any{
		"pane": {
			state("runStatus", domain.PropEnum), state("lastOutput", domain.PropText), state("lastHookAt", domain.PropString),
			state("captureSource", domain.PropString), state("summary", domain.PropText), state("touchedFiles", domain.PropJSON),
		},
		"turn": {
			state("status", domain.PropEnum), state(domain.TextStateProp, domain.PropEnum),
			state("hookAt", domain.PropString), state("hookEvent", domain.PropString), state("hookOpen", domain.PropBool),
		},
		"run": {
			state("status", domain.PropEnum), state("currentStep", domain.PropString), state("summary", domain.PropText), state("stepLogs", domain.PropJSON),
		},
		"pipeline": {state("status", domain.PropEnum), state("lastRunId", domain.PropRef)},
		"pomodoro": {state("remainingSec", domain.PropInt)},
	}
}

// seedLatestOnly marks those properties in the nouns, once. After that the nouns are the user's:
// a mark that is taken out stays out.
func seedLatestOnly(ctx context.Context, s *Store) error {
	if err := markLatestOnly(ctx, s, "history-latest-only-v1", "What the History Leaves Out", latestOnlyProps()); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-page-unread-v1", "The History Leaves Out Whether a Page Was Read", map[string][]map[string]any{
		"page": {{"name": "unread", "type": string(domain.PropBool)}},
	}); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-setting-chosen-v1", "The History Leaves Out What a Key Chose", map[string][]map[string]any{
		"setting": {{"name": "chosen", "type": string(domain.PropString), "description": "What you last chose with a key instead of the value, such as open>folded."}},
	}); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-branches-moved-v1", "The History Leaves Out When a Branch Moved", map[string][]map[string]any{
		"repo": {{"name": "branchesMovedAt", "type": string(domain.PropDateTime)}},
	}); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-pane-term-status-v1", "The History Leaves Out Terminal Activity", map[string][]map[string]any{
		"pane": {{
			"name":        "termStatus",
			"label":       "Terminal Activity",
			"type":        string(domain.PropEnum),
			"options":     []string{"active", "quiet", "exited"},
			"default":     "quiet",
			"description": "Raw pseudo-terminal output activity (active, quiet, exited), separate from agent or shell command status.",
		}},
	}); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-pane-last-work-v1", "The History Leaves Out When a Pane Last Worked", map[string][]map[string]any{
		"pane": {{"name": domain.LastWorkProp, "type": string(domain.PropString), "description": "When the program in the pane last stopped working."}},
	}); err != nil {
		return err
	}
	if err := markLatestOnly(ctx, s, "history-live-output-v1", "The History Leaves Out What Is Still Being Written", liveOutputProps()); err != nil {
		return err
	}
	return markHistory(ctx, s, domain.HistoryFinished, "history-finished-only-v1", "Old Steps of an Answer Can Go from the History", map[string][]map[string]any{
		"turn": {{"name": "response", "type": string(domain.PropText)}},
	})
}

func markLatestOnly(ctx context.Context, s *Store, id, title string, nouns map[string][]map[string]any) error {
	return markHistory(ctx, s, domain.HistoryLatest, id, title, nouns)
}

// markHistory says once in the nouns what the history keeps of these properties. What a noun says
// already stays.
func markHistory(ctx context.Context, s *Store, keep, id, title string, nouns map[string][]map[string]any) error {
	_, err := ApplySeedBatchOnce(ctx, s, id, title, "1", func() (int, error) {
		marked := 0
		for noun, specs := range nouns {
			rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
			if err != nil {
				continue // the user removed this noun
			}
			props, ok := rec.Props["properties"].([]any)
			if !ok {
				continue
			}
			for _, spec := range specs {
				at := slices.IndexFunc(props, func(p any) bool {
					have, _ := p.(map[string]any)
					return have["name"] == spec["name"]
				})
				if at < 0 {
					at, props = len(props), append(props, spec)
				}
				if have, ok := props[at].(map[string]any); ok && strings.TrimSpace(domain.FormatValue(have["history"])) == "" {
					have["history"] = keep
					marked++
				}
			}
			if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": props}); err != nil {
				return marked, err
			}
		}
		return marked, nil
	})
	return err
}
