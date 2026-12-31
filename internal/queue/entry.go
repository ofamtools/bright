// Package queue gathers entries, has each one made ready, and starts a pipeline with those that
// are. It knows nothing of what the entries are for. What it knows is in the store only, so a
// command can use it without a daemon, and nothing is lost when the daemon stops.
package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue/diag"
	"ofam.dev/mabuchii/internal/store"
)

const kind = "queue_entry"

// Entry is one thing to hand in, such as a branch.
type Entry struct {
	QueueID, Title, Branch, Commit, Text string
	Handoff                              string // what the next one has to know
	HandoffID                            string // first-class handoff record ID when handed in by reference
	TouchesPersistence                   bool   // stamped when the branch modifies persistence or locking files

	Values                       map[string]any
	LaneID, PaneID, TaskID, Path string
	RepoID                       string

	RepairOf      string // the release that this repairs, such as v1.2.3
	RepairRoot    string // the first release of the chain, empty: found out
	RepairAttempt int    // which repair for the root this is, 1 for the first. 0: counted

	At time.Time // zero: now
}

// Try is one step on the way to a reason.
type Try struct {
	What    string  `json:"what"`
	OK      bool    `json:"ok"`
	Result  string  `json:"result"`
	Seconds float64 `json:"seconds"`
}

// ErrNoBranch is what a Head answers when git says that the branch is not there. Any other error can
// pass, so the branch is looked at again.
var ErrNoBranch = errors.New("there is no such branch any more")

// Head says which commit the branch of an entry has now.
type Head func(ctx context.Context, entry domain.Record) (string, error)

// Stands says which commit a branch has now that the repo of an entry knows by this name, such as
// origin/main.
type Stands func(ctx context.Context, entry domain.Record, name string) (string, error)

// Add hands in. A branch that waits in the queue already keeps its place and gets the new text;
// with a newer commit than the one that is ready it is made ready again. A branch that is in no
// queue any more, or that a run has taken with an older commit, comes in as new work.
func Add(ctx context.Context, st *store.Store, e Entry) (domain.Record, error) {
	if _, err := st.Get(ctx, domain.Ref{Kind: "queue", ID: e.QueueID}); err != nil {
		return domain.Record{}, fmt.Errorf("queue %q: %w", e.QueueID, err)
	}
	if e.Title = cmp.Or(e.Title, e.Branch, domain.FirstLine(e.Text)); e.Title == "" {
		return domain.Record{}, errors.New("say what you hand in: a branch, a title or a text")
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	for range 20 {
		rec, err := e.add(ctx, st)
		if !errors.Is(err, errAgain) {
			return rec, err
		}
	}
	return domain.Record{}, errAgain
}

var errAgain = errors.New("somebody else changes this entry at the same time, try again")

func (e Entry) add(ctx context.Context, st *store.Store) (domain.Record, error) {
	all, err := entriesOf(ctx, st, e.QueueID, true)
	if err != nil {
		return domain.Record{}, err
	}
	if e.Branch == "" {
		return st.Create(ctx, kind, "", e.linked(all, domain.Record{}).fresh(""))
	}
	earlier := slices.DeleteFunc(slices.Clone(all), func(r domain.Record) bool {
		return r.StringProp("branch") != e.Branch || r.StringProp("repoId") != e.RepoID
	})
	last := ""
	if n := len(earlier); n > 0 {
		rec := earlier[n-1]
		e = e.linked(all, rec)
		state := rec.StringProp("state")
		if state == domain.EntryTaken && (e.Commit == "" || e.Commit == rec.StringProp("readyCommit")) {
			return rec, nil // nothing new since it was taken
		}
		if domain.EntryWaits(state) {
			rec, err := change(ctx, st, rec.ID, e.update(rec), state)
			if errors.As(err, new(*StateError)) {
				err = errAgain
			}
			return rec, err
		}
		last = rec.ID
	} else {
		e = e.linked(all, domain.Record{})
	}
	// The ID counts the hand-ins of the branch, so that two at the same moment are one.
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\x00%s\x00%s", e.QueueID, e.RepoID, e.Branch)
	id := ""
	for n := len(earlier) + 1; id == ""; n++ {
		next := fmt.Sprintf("entry-%x-%d", h.Sum64(), n)
		if !slices.ContainsFunc(earlier, func(r domain.Record) bool { return r.ID == next }) {
			id = next
		}
	}
	rec, err := st.Create(ctx, kind, id, e.fresh(last))
	if err != nil {
		if _, there := st.Get(ctx, domain.Ref{Kind: kind, ID: id}); there == nil {
			err = errAgain
		}
		return rec, err
	}
	return rec, e.closeMistaken(ctx, st, all)
}

// closeMistaken closes what was handed in for the same work from another branch and was stopped. A
// person would wait for nothing there. The same work has the same lane, repo and title.
func (e Entry) closeMistaken(ctx context.Context, st *store.Store, all []domain.Record) error {
	for _, r := range all {
		same := e.LaneID != "" && r.StringProp("laneId") == e.LaneID && r.StringProp("repoId") == e.RepoID && r.StringProp("title") == e.Title && r.StringProp("branch") != e.Branch
		if !same || r.StringProp("state") != domain.EntryStopped {
			continue
		}
		if err := Close(ctx, st, r.ID); err != nil && !errors.As(err, new(*StateError)) {
			return err
		}
	}
	return nil
}

// given is what the caller said, without what he left out.
func (e Entry) given() map[string]any {
	props := map[string]any{"title": e.Title}
	for key, value := range map[string]string{
		"text": e.Text, "handoff": e.Handoff, "handoffId": e.HandoffID, "path": e.Path, "laneId": e.LaneID, "paneId": e.PaneID, "taskId": e.TaskID,
	} {
		if value != "" {
			props[key] = value
		}
	}
	if e.TouchesPersistence {
		props["touchesPersistence"] = true
	}
	if len(e.Values) > 0 {
		props["values"] = e.Values
	}
	maps.Copy(props, e.repairProps())
	return props
}

// fresh is a new entry. replaces is the hand-in before it, which keeps its reason and its tries.
func (e Entry) fresh(replaces string) map[string]any {
	props := e.given()
	for key, value := range map[string]string{"branch": e.Branch, "commit": e.Commit, "repoId": e.RepoID, "replacesId": replaces} {
		if value != "" {
			props[key] = value
		}
	}
	props["queueId"], props["state"] = e.QueueID, domain.EntryGettingReady
	props["handedInAt"], props["askedAt"], props["stateSince"] = stamp(e.At), stamp(e.At), stamp(e.At)
	return props
}

// update is for an entry that waits in the queue. While a run makes it ready that goes on: a
// commit that comes too late for it is seen when it ends.
func (e Entry) update(rec domain.Record) map[string]any {
	props := e.given()
	atWork := rec.StringProp("state") == domain.EntryGettingReady || rec.StringProp("readyRunId") != "" && rec.StringProp("readyAt") == ""
	if atWork {
		return props
	}
	if rec.StringProp("state") == domain.EntryWaitsForYou {
		for key, value := range diag.RetryPatch(rec, e.Commit, e.At) {
			props[key] = value
		}
		return props
	}
	if e.Commit == "" || e.Commit == cmp.Or(rec.StringProp("readyCommit"), rec.StringProp("commit")) {
		return props
	}
	for key, value := range again(rec, e.Commit, "", e.At) {
		props[key] = value
	}
	props["state"], props["timesAgain"], props["clashTries"], props["failClass"], props["reason"] = domain.EntryGettingReady, nil, nil, nil, nil // somebody asked for it
	return props
}

// timesAgain is how often an entry is made ready again by itself before it waits for a person.
const timesAgain = 3

const newerCommit = "The branch has a newer commit than the one that was ready"

// again is a patch that has an entry made ready again, with the commit that it has now.
func again(e domain.Record, commit, reason string, at time.Time) map[string]any {
	return againWith(e, commit, reason, at, timesAgain)
}

// againWith is like again but honors a queue's maxRetries property (falling back to timesAgain when limit <= 0).
func againWith(e domain.Record, commit, reason string, at time.Time, limit int) map[string]any {
	if limit <= 0 {
		limit = timesAgain
	}
	times := e.IntProp("timesAgain") + 1
	props := to(domain.EntryGettingReady, reason, at)
	if times > limit {
		props = to(domain.EntryWaitsForYou, strings.TrimSpace(fmt.Sprintf("Made ready again %d times already\n%s", limit, reason)), at)
	}
	if commit != "" {
		props["commit"] = commit
	}
	props["timesAgain"], props["askedAt"] = times, stamp(at)
	for _, key := range []string{"readyAt", "readyRunId", "readyCommit", "goesAlong", "offeredAt"} {
		props[key] = nil
	}
	return props
}

// entriesOf are the entries of a queue, the oldest first.
func entriesOf(ctx context.Context, st *store.Store, queueID string, archived bool) ([]domain.Record, error) {
	all, err := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"queueId": queueID}, IncludeArchived: archived})
	slices.SortStableFunc(all, func(a, b domain.Record) int {
		return cmp.Or(domain.EntryTime(a, "handedInAt").Compare(domain.EntryTime(b, "handedInAt")), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return all, err
}

// StateError means that an entry is not in a state in which this can be done.
type StateError struct{ title, state string }

func (e *StateError) is(state any) bool { return e.state == state }

func (e *StateError) Error() string {
	return fmt.Sprintf("%q is %s, so this cannot be done with it now", e.title, strings.ReplaceAll(cmp.Or(e.state, "in no state"), "_", " "))
}

// change writes to an entry only while it is in one of the states from. Two that want the same
// entry at the same time get it one after the other, and the second one finds it changed.
func change(ctx context.Context, st *store.Store, id string, props map[string]any, from ...string) (domain.Record, error) {
	return st.PatchIf(ctx, domain.Ref{Kind: kind, ID: id}, props, func(now domain.Record) error { return isOneOf(now, from...) })
}

func isOneOf(e domain.Record, states ...string) error {
	if state := e.StringProp("state"); !slices.Contains(states, state) {
		return &StateError{title: e.Title(), state: state}
	}
	return nil
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

// to is a patch that brings an entry into a state.
func to(state, reason string, at time.Time) map[string]any {
	props := map[string]any{"state": state, "stateSince": stamp(at), "reason": nil, "sendingAt": nil, "failsOn": nil, "failsOnCommit": nil, "failClass": nil}
	if reason != "" {
		props["reason"] = reason
	}
	return props
}

const triesForm = `tries has to be a list such as [{"what": "The tests alone", "ok": false, "result": "2 of 40 failed", "seconds": 3.5}]`

// ParseTries reads a list of tries, also as JSON text. Another form is refused.
func ParseTries(v any) ([]Try, error) {
	if v == nil || v == "" {
		return nil, nil
	}
	raw, isText := v.(string)
	if !isText {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", triesForm, err)
		}
		raw = string(b)
	}
	var given []struct {
		What    string  `json:"what"`
		OK      *bool   `json:"ok"`
		Result  string  `json:"result"`
		Seconds float64 `json:"seconds"`
	}
	if err := json.Unmarshal([]byte(raw), &given); err != nil {
		return nil, fmt.Errorf("%s: %w", triesForm, err)
	}
	out := make([]Try, len(given))
	for i, g := range given {
		if strings.TrimSpace(g.What) == "" || g.OK == nil {
			return nil, fmt.Errorf("%s: number %d has no what or no ok", triesForm, i+1)
		}
		out[i] = Try{What: g.What, OK: *g.OK, Result: g.Result, Seconds: g.Seconds}
	}
	return out, nil
}
