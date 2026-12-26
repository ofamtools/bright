package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// settle brings an entry to where its run is.
func (k *Keeper) settle(ctx context.Context, e domain.Record, runs *runBook, now time.Time) (domain.Record, error) {
	switch e.StringProp("state") {
	case domain.EntryTaken:
		return k.settleTaken(ctx, e, runs, now)
	case domain.EntryGettingReady:
	case domain.EntryWaitsForYou:
		if e.StringProp("readyAt") != "" {
			return e, nil // it waits because of what came after it was ready
		}
	default:
		return e, nil
	}
	run, ok := runs.makes(e)
	switch {
	case !ok:
		return e, nil
	case runs.lost(run):
		return k.write(ctx, e, again(e, "", runs.trouble(run), now))
	case run.StringProp("status") == "passed":
		return k.isReady(ctx, e, run.ID, now)
	case domain.RunEnded(run):
		props := to(domain.EntryStopped, runs.trouble(run), now)
		props["readyRunId"] = run.ID
		return k.write(ctx, e, props)
	}
	props := to(domain.EntryGettingReady, "", now)
	if run.StringProp("status") == "needs_input" {
		props = to(domain.EntryWaitsForYou, cmp.Or(run.StringProp("summary"), run.StringProp("currentStep")), now)
	}
	props["readyRunId"] = run.ID
	return k.write(ctx, e, props)
}

// isReady is for an entry with which nothing more has to be done. It is ready for the commit that
// the pipeline named, or else for the one that the branch has now.
func (k *Keeper) isReady(ctx context.Context, e domain.Record, runID string, now time.Time) (domain.Record, error) {
	_, head := k.uses()
	props := to(domain.EntryReady, "", now)
	props["readyAt"] = stamp(now)
	if runID != "" {
		props["readyRunId"] = runID
	}
	if e.StringProp("branch") != "" {
		has := e.StringProp("commit")
		if head != nil {
			var err error
			if has, err = head(ctx, e); ctx.Err() != nil {
				return e, ctx.Err()
			} else if err != nil {
				return k.write(ctx, e, unreadable(err, now))
			}
		}
		named := e.StringProp("readyCommit")
		if props["readyCommit"] = cmp.Or(named, has); named != "" && head != nil && named != has {
			props = again(e, has, newerCommit, now)
		}
	}
	return k.write(ctx, e, props)
}

func (k *Keeper) settleTaken(ctx context.Context, e domain.Record, runs *runBook, now time.Time) (domain.Record, error) {
	run, there := runs.byName(e.StringProp("runId"))
	if !there {
		return k.write(ctx, e, to(domain.EntryWaitsForYou, "The run that took it is gone", now))
	}
	switch {
	case runs.live(run):
		return k.write(ctx, e, map[string]any{"runId": run.ID})
	case runs.lost(run) || run.StringProp("status") == "passed":
		why := run.Title() + " is through and did not say what became of this"
		if runs.lost(run) {
			why = runs.trouble(run)
		}
		props := to(domain.EntryReady, why, now)
		props["goesAlong"] = true
		return k.write(ctx, e, props)
	}
	return k.write(ctx, e, to(domain.EntryWaitsForYou, runs.trouble(run), now))
}

// passedOver is for what was ready when a run began that is over now, and is still ready. It
// must not start the same again and again: it goes along with the next, or waits for a person.
func (k *Keeper) passedOver(ctx context.Context, e domain.Record, runs *runBook, run domain.Record, since, now time.Time) (domain.Record, error) {
	if e.StringProp("state") != domain.EntryReady || domain.EntryTime(e, "readyAt").After(since) {
		return e, nil
	}
	if domain.RunEnded(run) && run.StringProp("status") != "passed" {
		return k.write(ctx, e, to(domain.EntryWaitsForYou, runs.trouble(run), now))
	}
	if e.BoolProp("goesAlong") {
		return e, nil
	}
	return k.write(ctx, e, map[string]any{"goesAlong": true, "reason": run.Title() + " is over and did not take this"})
}

// write changes an entry if it is still in the state in which it was read. If not, the next
// look sees the new one.
func (k *Keeper) write(ctx context.Context, e domain.Record, props map[string]any) (domain.Record, error) {
	was := e.StringProp("state")
	if props["state"] == was {
		delete(props, "stateSince")
		if props["reason"] == nil && was == domain.EntryGettingReady {
			delete(props, "reason") // why it is made ready again
		}
	}
	rec, err := change(ctx, k.store, e.ID, props, was)
	if errors.As(err, new(*StateError)) || errors.Is(err, store.ErrNotFound) {
		k.lookSoon()
		return k.store.Get(ctx, e.Ref())
	}
	return rec, err
}

// valuesOf is what the pipeline that makes an entry ready can read. earlier is the hand-in of the
// same branch before this one: why it came back, at which commit, and what its agent left. With the
// same commit nobody has repaired it yet. These are empty when it is the first one.
func valuesOf(e, earlier domain.Record) map[string]any {
	values := map[string]any{}
	if own, ok := e.Props["values"].(map[string]any); ok {
		maps.Copy(values, own)
	}
	for _, name := range []string{"title", "branch", "commit", "text", "handoff", "path", "paneId", "laneId", "taskId", "repoId", "queueId"} {
		values[name] = e.StringProp(name)
	}
	values["entryId"] = e.ID
	for _, name := range []string{"reason", "handoff", "commit"} {
		values["earlier"+strings.ToUpper(name[:1])+name[1:]] = earlier.StringProp(name)
	}
	// It came back with the commit that it was ready for: that can be one that repaired something.
	values["earlierCommit"] = cmp.Or(earlier.StringProp("readyCommit"), earlier.StringProp("commit"))
	return values
}

// dropRun ends the run that makes an entry ready which has left the queue.
func (k *Keeper) dropRun(e domain.Record, runs *runBook) {
	if state := e.StringProp("state"); state != domain.EntryClosed && state != domain.EntryGivenBack {
		return
	}
	run, ok := runs.makes(e)
	if c, can := k.start.(interface{ Cancel(runID string) bool }); ok && can && runs.follows(run) && !domain.RunEnded(run) {
		c.Cancel(run.ID)
	}
}

// hold lets the runs of a held queue stop before their next step, and go on after it. One that
// a person paused stays so.
func (k *Keeper) hold(ctx context.Context, q domain.Record, entries []domain.Record, runs *runBook) error {
	pauser, can := k.start.(pipeline.Pauser)
	if !can {
		return nil
	}
	if !q.BoolProp("held") {
		for _, run := range runs.heldBy(q.ID) {
			pauser.Resume(runs.latest(run).ID)
			if _, err := k.store.Patch(ctx, run.Ref(), map[string]any{"heldByQueueId": nil}); err != nil {
				return err
			}
		}
		return nil
	}
	var at []domain.Record
	if run, _, ok := runs.started(q.ID); ok {
		at = append(at, run)
	}
	for _, e := range entries {
		if run, ok := runs.makes(e); ok && domain.EntryWaits(e.StringProp("state")) {
			at = append(at, run)
		}
	}
	for _, run := range at {
		if run.StringProp("heldByQueueId") != "" || domain.RunEnded(run) || run.StringProp("status") == "paused" || !runs.follows(run) {
			continue
		}
		if pauser.Pause(run.ID) {
			if _, err := k.store.Patch(ctx, run.Ref(), map[string]any{"heldByQueueId": q.ID}); err != nil {
				return err
			}
		}
	}
	return nil
}

// tellOf lets the one who handed in know that it came back, once.
func (k *Keeper) tellOf(ctx context.Context, e domain.Record) error {
	state := e.StringProp("state")
	tell, _ := k.uses()
	if tell == nil || e.StringProp("told") != "" || state != domain.EntryGivenBack && state != domain.EntryStopped {
		return nil
	}
	told := "Nobody: it is not known who handed it in"
	if pane := e.StringProp("paneId"); pane != "" {
		text := fmt.Sprintf("%q came back from the queue. Why:\n%s\n\nWhen it is repaired, hand it in again (queue.add).", e.Title(), e.StringProp("reason"))
		note, err := tell(ctx, pane, text)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if told = cmp.Or(note, "Told"); err != nil {
			told = "Not told: " + err.Error()
		}
	}
	_, err := change(ctx, k.store, e.ID, map[string]any{"told": told}, state)
	if errors.As(err, new(*StateError)) {
		return nil
	}
	return err
}
