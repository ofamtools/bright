package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// historyRunSchema is where an older Bright remembered when old steps were counted or removed, and
// how many. They are records of history_run now, and foldTelemetry takes over what is here.
const historyRunSchema = `
CREATE TABLE IF NOT EXISTS history_runs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	rule       TEXT NOT NULL,
	removes    INTEGER NOT NULL,
	started_at TEXT NOT NULL,
	ended_at   TEXT NOT NULL DEFAULT '',
	done_to    INTEGER NOT NULL DEFAULT 0,
	entries    INTEGER NOT NULL DEFAULT 0,
	bytes      INTEGER NOT NULL DEFAULT 0,
	found_json TEXT NOT NULL DEFAULT ''
);
`

const (
	stepLasts = time.Minute // a text that stood this long was finished
	// stepWay is the version of how a step is recognised. Raise it when stepLasts or goesOn
	// change, or anything else in stepFinder, so that an old yes does not cover the new way.
	stepWay    = 1
	stepRead   = 100 // entries read at once, so that a save never waits long
	stepRemove = 200 // entries removed at once
)

// StepRule says which properties lose their old steps, and after how many days. Its state is
// what the owner says yes to.
type StepRule struct {
	days  int
	props map[string][]string // by noun
	off   string
}

// StepRule reads the rule from the settings and the nouns.
func (s *Store) StepRule(ctx context.Context) (StepRule, error) {
	setting := func(id string) (domain.Record, bool) {
		rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		return rec, err == nil
	}
	marked := map[string][]string{}
	nouns, err := s.List(ctx, domain.Query{Kind: "noun", IncludeArchived: true})
	if err != nil {
		return StepRule{}, err
	}
	for _, rec := range nouns {
		if props := rec.NounSchema().Finished(); len(props) > 0 {
			slices.Sort(props)
			marked[rec.ID] = props
		}
	}
	number, _ := setting(domain.HistoryStepDaysSetting)
	days, off := number.IntProp("value"), ""
	on, _ := setting(domain.HistoryStepsSetting)
	all, _ := setting(KeepAllHistorySetting)
	switch {
	case !on.BoolProp("value"):
		off = "The setting " + domain.HistoryStepsSetting + " is off, so nothing is removed"
	case all.BoolProp("value"):
		off = "The setting " + KeepAllHistorySetting + " is on, so nothing is removed"
	case days <= 0:
		off = "The setting " + domain.HistoryStepDaysSetting + " has no number of days, so nothing is removed"
	case len(marked) == 0:
		off = "No property of a noun is marked with history: " + domain.HistoryFinished + ", so nothing is removed"
	}
	return StepRule{days: days, props: marked, off: off}, nil
}

// Off says why the rule takes nothing. It is empty when it does.
func (r StepRule) Off() string { return r.off }

func (r StepRule) Days() int { return r.days }

func (r StepRule) nouns() []string { return slices.Sorted(maps.Keys(r.props)) }

// finder looks for the steps of one record of a noun.
func (r StepRule) finder(noun string, now time.Time, upTo int64) *stepFinder {
	return &stepFinder{props: r.props[noun], before: r.before(now), upTo: upTo}
}

func (r StepRule) before(now time.Time) time.Time { return now.AddDate(0, 0, -r.days) }

// Of names what loses its steps, such as turn.response.
func (r StepRule) Of() string {
	var out []string
	for noun, props := range r.props {
		for _, p := range props {
			out = append(out, noun+"."+p)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// Name changes with everything that decides what goes.
func (r StepRule) Name() string { return r.name(stepWay) }

func (r StepRule) name(way int) string {
	return fmt.Sprintf("older than %d days: %s (way %d)", r.days, r.Of(), way)
}

// historyEntry is what the rule has to know of a row of the history.
type historyEntry struct {
	seq     int64
	at      time.Time
	kind    string
	payload string
}

type entryRecord struct {
	Kind      string                     `json:"kind"`
	ID        string                     `json:"id"`
	CreatedAt string                     `json:"createdAt"`
	Props     map[string]json.RawMessage `json:"props"`
}

// openStep is an entry that is a step if what comes next says so.
type openStep struct {
	seq   int64
	at    time.Time
	bytes int
	waits map[string]string // the texts it wrote, until each has a next one
}

// stepFinder goes through the history of one record, the oldest entry first.
type stepFinder struct {
	props   []string
	before  time.Time
	upTo    int64
	seen    int // entries about the record itself
	old     int // those that are old enough
	open    []openStep
	steps   []openStep
	hasLate bool
}

// next looks at one more entry.
func (f *stepFinder) next(e historyEntry) {
	if !strings.HasPrefix(e.kind, "record.") {
		return
	}
	f.seen++
	old := e.seq <= f.upTo && e.at.Before(f.before)
	if old {
		f.old++
	} else {
		f.hasLate = true
	}
	var p struct {
		Before  *entryRecord `json:"before"`
		After   *entryRecord `json:"after"`
		BatchID string       `json:"batchId"`
	}
	broken := json.Unmarshal([]byte(e.payload), &p)
	if broken != nil || e.kind != "record.updated" || p.Before == nil || p.After == nil {
		f.open = nil // what was open was the last text before something else
		return
	}
	changed := changedValues(p.Before.Props, p.After.Props)
	f.settle(e.at, changed, p.Before.Props, p.After.Props)
	same := p.Before.Kind == p.After.Kind && p.Before.ID == p.After.ID && p.Before.CreatedAt == p.After.CreatedAt
	if !old || f.seen == 1 || !same || p.BatchID != "" {
		return
	}
	step := openStep{seq: e.seq, at: e.at, bytes: len(e.payload), waits: map[string]string{}}
	for _, name := range changed {
		text, ok := plainText(p.After.Props[name])
		if !ok || !slices.Contains(f.props, name) {
			return
		}
		step.waits[name] = text
	}
	f.open = append(f.open, step)
}

// settle decides about the open entries, now that a later one is there.
func (f *stepFinder) settle(at time.Time, changed []string, before, after map[string]json.RawMessage) {
	f.open = slices.DeleteFunc(f.open, func(o openStep) bool {
		for name, text := range o.waits {
			if !slices.Contains(changed, name) {
				continue
			}
			was, _ := plainText(before[name])
			now, ok := plainText(after[name])
			// After an undo the text before is not the one that this entry wrote.
			// A clock that was set back does not say how long it stood.
			stood := at.Sub(o.at)
			if !ok || was != text || stood < 0 || stood >= stepLasts || !goesOn(text, now) {
				return true // it was finished, or something else replaced it
			}
			delete(o.waits, name)
		}
		if len(o.waits) == 0 {
			f.steps = append(f.steps, o)
			return true
		}
		return false
	})
}

// done reports whether later entries cannot change the answer any more.
func (f *stepFinder) done() bool { return f.hasLate && len(f.open) == 0 }

// found is every step, and how many entries of the same age stay.
func (f *stepFinder) found() ([]openStep, int) { return f.steps, f.old - len(f.steps) }

func plainText(raw json.RawMessage) (string, bool) {
	var text string
	return text, len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil
}

// goesOn reports whether at least half of the lines of a text are in the next one too. If not,
// the next one is another text.
func goesOn(text, next string) bool {
	in := map[string]bool{}
	for line := range strings.Lines(next) {
		in[strings.TrimSpace(line)] = true
	}
	lines, still := 0, 0
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if lines++; in[line] {
			still++
		}
	}
	return lines > 0 && 2*still >= lines
}

// StepRun is one time that old steps were counted or removed.
type StepRun struct {
	Rule           string
	Removes        bool
	Started, Ended time.Time // without an end it runs, or it was cut off
	Entries        int
	Bytes          uint64
	Found          domain.HistorySteps
}

// LookForSteps counts what the rule takes. It changes nothing.
func (s *Store) LookForSteps(ctx context.Context, rule StepRule, now time.Time) (domain.HistorySteps, error) {
	found, _, err := s.walkSteps(ctx, rule, now, 0, nil)
	return found, err
}

// RememberSteps keeps what a look found, for the page that shows it.
func (s *Store) RememberSteps(ctx context.Context, found domain.HistorySteps, now time.Time) error {
	at := now.UTC().Format(checkTime)
	_, err := s.addTelemetry(ctx, historyRunKind, now, map[string]any{
		"title": found.Rule, "rule": found.Rule, "removes": false, "startedAt": at, "endedAt": at, "doneTo": 0, "entries": found.Entries, "bytes": found.Bytes, "found": found,
	})
	return err
}

// RemoveSteps removes what the rule takes, a few entries at a time. Before each piece it asks may,
// which returns an error when it has to end.
func (s *Store) RemoveSteps(ctx context.Context, rule StepRule, now time.Time, may func(context.Context) error) (domain.HistorySteps, error) {
	if off := rule.Off(); off != "" {
		return domain.HistorySteps{}, errors.New(off)
	}
	runs, err := s.telemetry(ctx, historyRunKind)
	if err != nil {
		return domain.HistorySteps{}, err
	}
	var from int64
	for _, rec := range runs {
		if rec.BoolProp("removes") && rec.StringProp("endedAt") != "" && rec.StringProp("rule") == rule.Name() {
			from = max(from, int64(rec.IntProp("doneTo")))
		}
	}
	run, err := s.addTelemetry(ctx, historyRunKind, now, map[string]any{
		"title": rule.Name(), "rule": rule.Name(), "removes": true, "startedAt": now.UTC().Format(checkTime), "endedAt": "", "doneTo": 0, "entries": 0, "bytes": 0,
	})
	if err != nil {
		return domain.HistorySteps{}, err
	}
	found, doneTo, err := s.walkSteps(ctx, rule, now, from, func(ref domain.Ref, steps []openStep) error {
		for piece := range slices.Chunk(steps, stepRemove) {
			if err := may(ctx); err != nil {
				return err
			}
			if err := s.removeEntries(ctx, run, ref, piece); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return found, err
	}
	raw, err := json.Marshal(found)
	if err != nil {
		return found, err
	}
	_, err = s.writeTelemetry(ctx, historyRunKind, `UPDATE records SET props_json=json_set(props_json,'$.endedAt',?3,'$.doneTo',?4,'$.found',json(?5)) WHERE kind=?1 AND id=?2 RETURNING id`,
		historyRunKind, run, time.Now().UTC().Format(checkTime), doneTo, string(raw))
	return found, err
}

// removeEntries takes one piece out of the history and counts it in the same transaction.
func (s *Store) removeEntries(ctx context.Context, run string, ref domain.Ref, steps []openStep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	gone, bytes := int64(0), 0
	for _, step := range steps {
		res, err := tx.ExecContext(ctx, `DELETE FROM events WHERE seq=? AND ref_kind=? AND ref_id=? AND kind='record.updated'`, step.seq, ref.Kind, ref.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			gone, bytes = gone+n, bytes+step.bytes
		}
	}
	if _, err := s.telemetryTx(ctx, tx, historyRunKind, `UPDATE records SET props_json=json_set(props_json,'$.entries',COALESCE(json_extract(props_json,'$.entries'),0)+?3,
		'$.bytes',COALESCE(json_extract(props_json,'$.bytes'),0)+?4) WHERE kind=?1 AND id=?2 RETURNING id`, historyRunKind, run, gone, bytes); err != nil {
		return err
	}
	return s.commitLocked(tx)
}

// walkSteps goes through every record with old entries after from, and hands over its steps.
func (s *Store) walkSteps(ctx context.Context, rule StepRule, now time.Time, from int64, take func(domain.Ref, []openStep) error) (domain.HistorySteps, int64, error) {
	found := domain.HistorySteps{Rule: rule.Name(), Days: rule.Days(), Off: rule.Off()}
	if found.Off != "" {
		return found, 0, nil
	}
	upTo, err := s.lastEntryBefore(ctx, rule.before(now))
	if err != nil {
		return found, 0, err
	}
	for _, noun := range rule.nouns() {
		ids, err := s.recordIDs(ctx, `SELECT DISTINCT ref_id FROM events WHERE ref_kind=? AND seq>? AND seq<=?`, noun, from, upTo)
		if err != nil {
			return found, 0, err
		}
		for _, id := range ids {
			ref := domain.Ref{Kind: noun, ID: id}
			f := rule.finder(noun, now, upTo)
			if err := s.findSteps(ctx, ref, f); err != nil {
				return found, 0, err
			}
			steps, kept := f.found()
			one := domain.HistoryStepsExample{Ref: ref, Entries: len(steps), Kept: kept}
			for i, step := range steps {
				one.Bytes += uint64(step.bytes)
				if i == 0 || step.at.Before(one.First) {
					one.First = step.at
				}
				if step.at.After(one.Last) {
					one.Last = step.at
				}
			}
			if len(steps) > 0 {
				rec, _ := s.Get(ctx, ref) // it can be deleted
				if one.Title = rec.Title(); one.Title == "" {
					one.Title = ref.String()
				}
				if take != nil {
					if err := take(ref, steps); err != nil {
						return found, 0, err
					}
				}
			}
			found.Add(one)
		}
	}
	return found, upTo, nil
}

func (s *Store) findSteps(ctx context.Context, ref domain.Ref, f *stepFinder) error {
	for after := int64(0); ; {
		entries, err := s.entriesAfter(ctx, ref, after)
		if err != nil {
			return err
		}
		for _, e := range entries {
			f.next(e)
			after = e.seq
		}
		if len(entries) < stepRead || f.done() {
			return nil
		}
	}
}

func (s *Store) entriesAfter(ctx context.Context, ref domain.Ref, after int64) ([]historyEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT seq, ts, kind, payload_json FROM events WHERE ref_kind=? AND ref_id=? AND seq>? ORDER BY seq LIMIT ?`, ref.Kind, ref.ID, after, stepRead)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []historyEntry
	for rows.Next() {
		var e historyEntry
		var at string
		if err := rows.Scan(&e.seq, &at, &e.kind, &e.payload); err != nil {
			return nil, err
		}
		if e.at, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, fmt.Errorf("history entry %d: %w", e.seq, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// lastEntryBefore looks for the newest entry that is older than a time. Times have no index, but
// they grow with the number of the entry.
func (s *Store) lastEntryBefore(ctx context.Context, before time.Time) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return 0, err
	}
	var low, high int64 // low is old enough, high+1 is not
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0) FROM events`).Scan(&high); err != nil {
		return 0, err
	}
	for low < high {
		mid := low + (high-low+1)/2
		var seq int64
		var text string
		if err := db.QueryRowContext(ctx, `SELECT seq, ts FROM events WHERE seq<=? ORDER BY seq DESC LIMIT 1`, mid).Scan(&seq, &text); errors.Is(err, sql.ErrNoRows) {
			low = mid
			continue
		} else if err != nil {
			return 0, err
		}
		at, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return 0, fmt.Errorf("history entry %d: %w", seq, err)
		}
		if at.Before(before) {
			low = mid
		} else {
			high = seq - 1
		}
	}
	return low, nil
}

// StepRuns lists the last runs, the newest first.
func (s *Store) StepRuns(ctx context.Context, removes bool, limit int) ([]StepRun, error) {
	recs, err := s.telemetry(ctx, historyRunKind)
	if err != nil {
		return nil, err
	}
	var out []StepRun
	for _, rec := range recs {
		if len(out) == limit {
			break
		}
		if rec.BoolProp("removes") != removes {
			continue
		}
		run := StepRun{
			Rule: rec.StringProp("rule"), Removes: removes, Started: telemetryTime(rec, "startedAt"), Ended: telemetryTime(rec, "endedAt"),
			Entries: rec.IntProp("entries"), Bytes: uint64(rec.IntProp("bytes")),
		}
		raw, err := json.Marshal(rec.Props["found"])
		if err == nil {
			err = json.Unmarshal(raw, &run.Found)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

// StepsRemoved is everything that was removed so far.
func (s *Store) StepsRemoved(ctx context.Context) (entries int, bytes uint64, err error) {
	recs, err := s.telemetry(ctx, historyRunKind)
	for _, rec := range recs {
		if rec.BoolProp("removes") {
			entries, bytes = entries+rec.IntProp("entries"), bytes+uint64(rec.IntProp("bytes"))
		}
	}
	return entries, bytes, err
}
