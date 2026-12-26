package queue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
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
	before, err := runAndBefore(ctx, st, run)
	if err != nil {
		return Taken{}, err
	}
	var got []domain.Record
	for _, e := range entries {
		if e.StringProp("state") != domain.EntryTaken || !slices.Contains(before, e.StringProp("runId")) {
			continue
		}
		rec, err := change(ctx, st, e.ID, map[string]any{"runId": runID}, domain.EntryTaken)
		if err != nil {
			return Taken{}, err
		}
		got = append(got, rec)
	}
	if len(got) > 0 {
		return listed(got), nil
	}
	for _, e := range entries {
		if e.StringProp("state") != domain.EntryReady {
			continue
		}
		props, err := newer(ctx, e, head, time.Now())
		if err != nil {
			return Taken{}, err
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
// or nil when it is still right. A branch that cannot be read waits for a person.
func newer(ctx context.Context, e domain.Record, head Head, now time.Time) (map[string]any, error) {
	if head == nil || e.StringProp("branch") == "" {
		return nil, nil
	}
	commit, err := head(ctx, e)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return unreadable(err, now), nil
	case commit != e.StringProp("readyCommit"):
		return again(e, commit, newerCommit, now), nil
	}
	return nil, nil
}

func unreadable(err error, now time.Time) map[string]any {
	props := to(domain.EntryWaitsForYou, "Its branch cannot be read\n"+err.Error(), now)
	props["readyAt"], props["readyRunId"], props["readyCommit"] = nil, nil, nil // so that a start by hand has it made ready again
	props["askedAt"] = stamp(now)
	return props
}

// runAndBefore is a run with those that it goes on for.
func runAndBefore(ctx context.Context, st *store.Store, run domain.Record) ([]string, error) {
	ids := []string{run.ID}
	for from := run.StringProp("goesOnFrom"); from != "" && !slices.Contains(ids, from); from = run.StringProp("goesOnFrom") {
		ids = append(ids, from)
		var err error
		if run, err = st.Get(ctx, domain.Ref{Kind: "run", ID: from}); errors.Is(err, store.ErrNotFound) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	return ids, nil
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

// OfRun are the entries with these branches, or commits, that a run took. One that it did not
// take is refused, so that a mistake in a step is seen.
func OfRun(ctx context.Context, st *store.Store, runID string, branches []string) ([]string, error) {
	all, err := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"runId": runID}})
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

// UseCommit says for which commit an entry becomes ready. Without it that is the one which the
// branch has when the run ends that makes it ready.
func UseCommit(ctx context.Context, st *store.Store, entryID, commit string) error {
	return move(ctx, st, entryID, map[string]any{"readyCommit": commit}, domain.EntryGettingReady, domain.EntryWaitsForYou)
}

// Done says that the work with an entry is over and it is in. Without that a run that passes
// leaves the entry in the queue.
func Done(ctx context.Context, st *store.Store, entryID string) error {
	return move(ctx, st, entryID, to(domain.EntryDone, "", time.Now()), domain.EntryTaken, domain.EntryReady, domain.EntryWaitsForYou)
}

// PutBack says that this run does not use the entry. It is made ready again, for the next one.
func PutBack(ctx context.Context, st *store.Store, entryID, reason string) error {
	rec, err := st.Get(ctx, domain.Ref{Kind: kind, ID: entryID})
	if err != nil {
		return err
	}
	if state := rec.StringProp("state"); state == domain.EntryGettingReady || state == domain.EntryReady {
		return nil
	}
	return move(ctx, st, entryID, again(rec, rec.StringProp("readyCommit"), reason, time.Now()), domain.EntryTaken)
}

// GiveBack gives an entry back to the one who handed it in. tries say how it was found out.
func GiveBack(ctx context.Context, st *store.Store, entryID, reason string, tries ...Try) error {
	if reason = strings.TrimSpace(reason); reason == "" {
		return errors.New("say why it is given back")
	}
	props := to(domain.EntryGivenBack, reason, time.Now())
	if len(tries) > 0 {
		props["tries"] = tries
	}
	return move(ctx, st, entryID, props, domain.EntryGettingReady, domain.EntryReady, domain.EntryTaken, domain.EntryWaitsForYou)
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
	var other *StateError
	if errors.As(err, &other) && other.state == props["state"] {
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
		props["goesAlong"], props["timesAgain"] = nil, nil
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
