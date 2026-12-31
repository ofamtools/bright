package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue/diag"
	"ofam.dev/mabuchii/internal/store"
)

// Taken is what a run got, the oldest first. The lists belong together line by line.
type Taken struct {
	Answer   string           `json:"answer"` // taken, or nothing
	EntryIDs []string         `json:"entryIds"`
	Titles   []string         `json:"titles"`
	Branches []string         `json:"branches"`
	Commits  []string         `json:"commits"`
	Texts    []string         `json:"texts"`
	Values   []map[string]any `json:"values"`
}

// Take gives a run what is ready, each with the commit that is ready. An entry whose branch has
// a newer one is not taken: it is made ready again and goes with the next run. A run that has
// taken something already gets just that again, with the same commits, and so does one that goes
// on for a run that a restart cut off. Without head nobody looks at the branches.
func Take(ctx context.Context, st *store.Store, queueID, runID string, head Head) (Taken, error) {
	run, err := st.Get(ctx, domain.Ref{Kind: "run", ID: runID})
	if err != nil {
		return Taken{}, fmt.Errorf("the run %q: %w", runID, err)
	}
	if domain.RunEnded(run) {
		return Taken{}, fmt.Errorf("the run %s has ended, it can take nothing more", runID)
	}
	entries, err := entriesOf(ctx, st, queueID, false)
	if err != nil {
		return Taken{}, err
	}
	before, err := st.RunAndBefore(ctx, runID)
	if err != nil {
		return Taken{}, err
	}
	had := func(id string) bool {
		return slices.ContainsFunc(before, func(r domain.Record) bool { return r.ID == id })
	}
	var got []domain.Record
	for _, e := range entries {
		if e.StringProp("state") != domain.EntryTaken || !had(e.StringProp("runId")) {
			continue
		}
		rec, err := change(ctx, st, e.ID, map[string]any{"runId": runID, "sendingAt": nil}, domain.EntryTaken)
		if err != nil {
			return Taken{}, err
		}
		got = append(got, rec)
	}
	if len(got) > 0 {
		return listed(got), nil
	}
	var maxBatch, maxRetries int
	if q, qerr := st.Get(ctx, domain.Ref{Kind: "queue", ID: queueID}); qerr == nil {
		maxBatch, maxRetries = q.IntProp("maxBatch"), q.IntProp("maxRetries")
	}
	for _, e := range entries {
		if maxBatch > 0 && len(got) >= maxBatch {
			break
		}
		if e.StringProp("state") != domain.EntryReady {
			continue
		}
		props, unsure, err := newerWith(ctx, e, head, time.Now(), maxRetries)
		if err != nil {
			return Taken{}, err
		}
		if unsure {
			props["offeredAt"] = nil // it was not passed over, so it can start the next run
		}
		if props == nil {
			props = to(domain.EntryTaken, "", time.Now())
			props["runId"], props["goesAlong"] = runID, nil
		}
		rec, err := change(ctx, st, e.ID, props, domain.EntryReady)
		if errors.As(err, new(*StateError)) {
			continue // somebody was faster
		}
		if err != nil {
			return Taken{}, err
		}
		if rec.StringProp("state") == domain.EntryTaken {
			got = append(got, rec)
		}
	}
	return listed(got), nil
}

// newer is what becomes of an entry that is ready for another commit than its branch has now,
// or nil when it is still right. unsure is true when nobody can say it at this moment: then the entry
// stays as it is and says why.
func newer(ctx context.Context, e domain.Record, head Head, now time.Time) (props map[string]any, unsure bool, err error) {
	return newerWith(ctx, e, head, now, timesAgain)
}

func newerWith(ctx context.Context, e domain.Record, head Head, now time.Time, maxRetries int) (props map[string]any, unsure bool, err error) {
	if head == nil || e.StringProp("branch") == "" {
		return nil, false, nil
	}
	commit, err := head(ctx, e)
	switch {
	case ctx.Err() != nil:
		return nil, false, ctx.Err()
	case errors.Is(err, ErrNoBranch):
		return unreadable(err, now), false, nil
	case err != nil:
		return lookLater(err), true, nil
	case commit != e.StringProp("readyCommit"):
		return againWith(e, commit, newerCommit, now, maxRetries), false, nil
	}
	return nil, false, nil
}

// lookLater keeps an entry where it is until git can say something about its branch.
func lookLater(err error) map[string]any {
	return map[string]any{"reason": "Its branch cannot be read just now, Mabuchii looks again\n" + err.Error()}
}

func unreadable(err error, now time.Time) map[string]any {
	props := to(domain.EntryWaitsForYou, "Its branch cannot be read\n"+err.Error(), now)
	props["readyAt"], props["readyRunId"], props["readyCommit"] = nil, nil, nil // so that a start by hand has it made ready again
	props["askedAt"] = stamp(now)
	return props
}

func listed(entries []domain.Record) Taken {
	t := Taken{Answer: "nothing", EntryIDs: []string{}, Titles: []string{}, Branches: []string{}, Commits: []string{}, Texts: []string{}, Values: []map[string]any{}}
	for _, e := range entries {
		t.Answer = "taken"
		t.EntryIDs = append(t.EntryIDs, e.ID)
		t.Titles = append(t.Titles, e.Title())
		t.Branches = append(t.Branches, e.StringProp("branch"))
		t.Commits = append(t.Commits, e.StringProp("readyCommit"))
		t.Texts = append(t.Texts, e.StringProp("text"))
		values, _ := e.Props["values"].(map[string]any)
		t.Values = append(t.Values, values)
	}
	return t
}

// takenBy are all entries that a run took, also under the ID that it had before a restart, and also
// those that left it since. What it still has comes first.
func takenBy(ctx context.Context, st *store.Store, runID string) ([]domain.Record, error) {
	runs, err := st.RunAndBefore(ctx, runID)
	if err != nil {
		return nil, err
	}
	ids := []string{runID} // the record of the run can be gone
	for _, run := range runs {
		if run.ID != runID {
			ids = append(ids, run.ID)
		}
	}
	var all []domain.Record
	for _, id := range ids {
		some, err := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"runId": id}})
		if err != nil {
			return nil, err
		}
		all = append(all, some...)
	}
	left := func(e domain.Record) int {
		if e.StringProp("state") == domain.EntryTaken {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b domain.Record) int { return left(a) - left(b) })
	return all, nil
}

// OfRun are the entries with these branches, or commits, that a run took. One that it did not
// take is refused, so that a mistake in a step is seen.
func OfRun(ctx context.Context, st *store.Store, runID string, branches []string) ([]string, error) {
	all, err := takenBy(ctx, st, runID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range branches {
		i := slices.IndexFunc(all, func(e domain.Record) bool { return e.StringProp("branch") == b || e.StringProp("readyCommit") == b })
		if i < 0 {
			return nil, fmt.Errorf("the run %s has taken no entry with the branch or commit %q", runID, b)
		}
		ids = append(ids, all[i].ID)
	}
	return ids, nil
}

// UseCommit says for which commit an entry becomes ready. Without it that is the one which was handed
// in. When the branch has another one by the time the run ends, the entry is made ready again: nobody
// said yes to that one.
func UseCommit(ctx context.Context, st *store.Store, entryID, commit string) error {
	return move(ctx, st, entryID, map[string]any{"readyCommit": commit}, domain.EntryGettingReady, domain.EntryWaitsForYou)
}

// Done says that the work with an entry is over and it is in. Without that a run that passes
// leaves the entry in the queue.
func Done(ctx context.Context, st *store.Store, entryID string) error {
	return move(ctx, st, entryID, to(domain.EntryDone, "", time.Now()), domain.EntryTaken, domain.EntryReady, domain.EntryWaitsForYou)
}

// PutBack says that this run does not use the entry. Batch-clash deferrals track clashTries
// separately without charging timesAgain. A step that is run again after a restart changes nothing,
// also when the entry waits for a person since.
func PutBack(ctx context.Context, st *store.Store, entryID, reason string) error {
	rec, err := st.Get(ctx, domain.Ref{Kind: kind, ID: entryID})
	if err != nil {
		return err
	}
	if isOneOf(rec, domain.EntryGettingReady, domain.EntryReady, domain.EntryGivenBack) == nil {
		return nil
	}
	var maxRetries, clashLimit int
	if q, qerr := st.Get(ctx, domain.Ref{Kind: "queue", ID: rec.StringProp("queueId")}); qerr == nil {
		maxRetries, clashLimit = q.IntProp("maxRetries"), q.IntProp("clashLimit")
	}
	if diag.IsBatchClash(reason) {
		return move(ctx, st, entryID, diag.ClashPatchWithLimit(rec, rec.StringProp("readyCommit"), reason, time.Now(), clashLimit), domain.EntryTaken)
	}
	return move(ctx, st, entryID, againWith(rec, rec.StringProp("readyCommit"), reason, time.Now(), maxRetries), domain.EntryTaken)
}

// RetryEntry resets retry counters and stale failure state for a single waiting entry. It is refused
// while the run that makes the entry ready waits for an answer: a second one would start beside it.
func RetryEntry(ctx context.Context, st *store.Store, entryID string, head Head) (domain.Record, error) {
	rec, err := st.Get(ctx, domain.Ref{Kind: kind, ID: entryID})
	if err != nil {
		return domain.Record{}, err
	}
	making := ""
	if rec.StringProp("readyAt") == "" {
		making = rec.StringProp("readyRunId")
	}
	if making != "" {
		run, rerr := st.RunNow(ctx, making)
		if rerr != nil && !errors.Is(rerr, store.ErrNotFound) {
			return domain.Record{}, rerr
		}
		if rerr == nil && !domain.RunEnded(run) {
			return domain.Record{}, fmt.Errorf("%q waits for an answer in %s, so answer that instead of trying it again", rec.Title(), run.Title())
		}
	}
	commit := ""
	if head != nil && rec.StringProp("branch") != "" {
		if c, herr := head(ctx, rec); ctx.Err() != nil || errors.Is(herr, ErrNoBranch) {
			return domain.Record{}, cmp.Or(ctx.Err(), herr)
		} else if herr == nil {
			commit = c
		}
	}
	return st.PatchIf(ctx, rec.Ref(), diag.RetryPatch(rec, commit, time.Now()), func(now domain.Record) error {
		if now.StringProp("readyRunId") != rec.StringProp("readyRunId") || now.StringProp("readyAt") != rec.StringProp("readyAt") {
			return errAgain
		}
		return isOneOf(now, domain.EntryWaitsForYou)
	})
}

// GiveBack gives an entry back to the one who handed it in. tries say how it was found out. It is
// refused while the entry goes out: then it is too late.
func GiveBack(ctx context.Context, st *store.Store, entryID, reason string, tries ...Try) error {
	if reason = strings.TrimSpace(reason); reason == "" {
		return errors.New("say why it is given back")
	}
	props := to(domain.EntryGivenBack, reason, time.Now())
	if len(tries) > 0 {
		props["tries"] = tries
	}
	_, err := st.PatchIf(ctx, domain.Ref{Kind: kind, ID: entryID}, props, func(now domain.Record) error {
		if now.StringProp("state") == domain.EntryTaken && now.StringProp("sendingAt") != "" {
			return fmt.Errorf("%q is going out right now, so it cannot be given back any more", now.Title())
		}
		return isOneOf(now, domain.EntryGettingReady, domain.EntryReady, domain.EntryTaken, domain.EntryWaitsForYou)
	})
	return unlessThere(err, props)
}

// Close takes an entry out of the queue. What a run has taken can only be given back.
func Close(ctx context.Context, st *store.Store, entryID string) error {
	props := to(domain.EntryClosed, "", time.Now())
	delete(props, "reason") // why it came back stays to be read
	return move(ctx, st, entryID, props, domain.EntryGettingReady, domain.EntryReady, domain.EntryWaitsForYou, domain.EntryGivenBack, domain.EntryStopped)
}

// move is change for one who asks for it. When the entry is there already nothing happens, so a
// step that is run again after a restart does no harm.
func move(ctx context.Context, st *store.Store, id string, props map[string]any, from ...string) error {
	_, err := change(ctx, st, id, props, from...)
	return unlessThere(err, props)
}

func unlessThere(err error, props map[string]any) error {
	var other *StateError
	if errors.As(err, &other) && other.is(props["state"]) {
		return nil
	}
	return err
}

// Hold lets nothing more start from a queue, or lets it go on.
func Hold(ctx context.Context, st *store.Store, queueID string, on bool) error {
	_, err := st.Patch(ctx, domain.Ref{Kind: "queue", ID: queueID}, map[string]any{"held": on})
	return err
}

// StartNow asks for a start with what is ready. What waits for a person because something went
// wrong is tried again with it.
func StartNow(ctx context.Context, st *store.Store, queueID string) error {
	entries, err := entriesOf(ctx, st, queueID, false)
	if err != nil {
		return err
	}
	now, some := time.Now(), false
	for _, e := range entries {
		state := e.StringProp("state")
		some = some || state == domain.EntryReady
		if state != domain.EntryWaitsForYou {
			continue
		}
		props := to(domain.EntryReady, "", now)
		if e.StringProp("readyAt") != "" {
			props["readyAt"] = stamp(now)
		} else if e.StringProp("readyRunId") != "" {
			continue // a run waits with it for an answer
		} else {
			props = to(domain.EntryGettingReady, "", now)
			props["askedAt"], props["readyCommit"] = stamp(now), nil
		}
		props["goesAlong"], props["timesAgain"], props["clashTries"], props["failClass"], props["offeredAt"] = nil, nil, nil, nil, nil
		if err := move(ctx, st, e.ID, props, domain.EntryWaitsForYou); err != nil && !errors.As(err, new(*StateError)) {
			return err
		}
		some = true
	}
	if !some {
		return errors.New("nothing in this queue is ready")
	}
	_, err = st.Patch(ctx, domain.Ref{Kind: "queue", ID: queueID}, map[string]any{"startNow": true, "startNowAt": stamp(now)})
	return err
}
