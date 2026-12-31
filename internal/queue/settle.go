package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/queue/diag"
	"ofam.dev/mabuchii/internal/store"
)

// settle brings an entry to where its run is.
func (k *Keeper) settle(ctx context.Context, q, e domain.Record, runs *runBook, now time.Time) (domain.Record, error) {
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
		return k.write(ctx, e, againWith(e, "", runs.trouble(run), now, q.IntProp("maxRetries")))
	case run.StringProp("status") == "passed":
		return k.isReady(ctx, q, e, run.ID, now)
	case domain.RunEnded(run):
		why, class := runs.troubleInfo(run)
		props := to(domain.EntryStopped, why, now)
		props["readyRunId"] = run.ID
		diag.SetClass(props, class)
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
// the pipeline named, or else for the one that was handed in. When the branch has another one now,
// nobody said yes to that, so the entry is made ready again.
func (k *Keeper) isReady(ctx context.Context, q, e domain.Record, runID string, now time.Time) (domain.Record, error) {
	_, head := k.uses()
	props := to(domain.EntryReady, "", now)
	props["readyAt"], props["offeredAt"] = stamp(now), nil
	if runID != "" {
		props["readyRunId"] = runID
	}
	if e.StringProp("branch") != "" {
		has := e.StringProp("commit")
		if head != nil {
			var err error
			if has, err = head(ctx, e); ctx.Err() != nil {
				return e, ctx.Err()
			} else if errors.Is(err, ErrNoBranch) {
				return k.write(ctx, e, unreadable(err, now))
			} else if err != nil {
				return k.say(ctx, e, lookLater(err))
			}
		}
		named := cmp.Or(e.StringProp("readyCommit"), e.StringProp("commit"), has)
		if props["readyCommit"] = named; has != "" && head != nil && named != has {
			props = againWith(e, has, newerCommit, now, q.IntProp("maxRetries"))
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
	why, class := runs.troubleInfo(run)
	props := to(domain.EntryWaitsForYou, why, now)
	diag.SetClass(props, class)
	if name, commit := diag.FailedOn(run); name != "" {
		props["reason"] = why + "\nIt is ready again by itself when " + name + " has another commit"
		props["failsOn"], props["failsOnCommit"] = name, commit
	}
	return k.write(ctx, e, props)
}

// repairedMeanwhile is for an entry that waits only because its run failed without any entry too. When
// that branch has another commit it is ready again, for the commit that was reviewed. It fails there
// once more at most, and then waits for the next one.
func (k *Keeper) repairedMeanwhile(ctx context.Context, e domain.Record, now time.Time) (domain.Record, error) {
	name, stands := e.StringProp("failsOn"), k.standing()
	if name == "" || stands == nil || e.StringProp("state") != domain.EntryWaitsForYou || e.StringProp("readyAt") == "" {
		return e, nil
	}
	commit, err := stands(ctx, e, name)
	if ctx.Err() != nil {
		return e, ctx.Err()
	}
	if err != nil || commit == "" || commit == e.StringProp("failsOnCommit") {
		return e, nil // the next look asks again
	}
	props := to(domain.EntryReady, "Tried again: "+name+" has another commit", now)
	props["readyAt"], props["goesAlong"], props["offeredAt"], props["timesAgain"], props["clashTries"] = stamp(now), nil, nil, nil, nil
	return k.write(ctx, e, props)
}

// passedOver is for what was ready when a run began that is over now, and is still ready. It
// must not start the same again and again: it goes along with the next, or waits for a person.
func (k *Keeper) passedOver(ctx context.Context, e domain.Record, runs *runBook, run domain.Record, begin startOf, now time.Time) (domain.Record, error) {
	if e.StringProp("state") != domain.EntryReady || !begin.had(e) {
		return e, nil
	}
	if domain.RunEnded(run) && run.StringProp("status") != "passed" {
		why, class := runs.troubleInfo(run)
		props := to(domain.EntryWaitsForYou, why, now)
		diag.SetClass(props, class)
		return k.write(ctx, e, props)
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

// say changes what an entry says about itself, and nothing when it says that already.
func (k *Keeper) say(ctx context.Context, e domain.Record, props map[string]any) (domain.Record, error) {
	for name, value := range props {
		if e.StringProp(name) != value {
			return k.write(ctx, e, props)
		}
	}
	return e, nil
}

// notFromTomorrow brings the times of an entry back to now after the clock went back. A queue would
// wait until the clock is there again.
func (k *Keeper) notFromTomorrow(ctx context.Context, e domain.Record, now time.Time) (domain.Record, error) {
	const littleWhile = 5 * time.Second // it can have come in during this look
	props := map[string]any{}
	for _, name := range []string{"handedInAt", "readyAt"} {
		if domain.EntryTime(e, name).After(now.Add(littleWhile)) {
			props[name] = stamp(now)
		}
	}
	if len(props) == 0 || !domain.EntryWaits(e.StringProp("state")) {
		return e, nil
	}
	return k.write(ctx, e, props)
}

// valuesOf is what the pipeline that makes an entry ready can read. earlier is the hand-in of the
// same branch before this one: why it came back, at which commit, and what its agent left. With the
// same commit nobody has repaired it yet. These are empty when it is the first one.
func valuesOf(e, earlier domain.Record) map[string]any {
	values := map[string]any{}
	if own, ok := e.Props["values"].(map[string]any); ok {
		maps.Copy(values, own)
	}
	for _, name := range []string{"title", "branch", "commit", "text", "handoff", "path", "paneId", "laneId", "taskId", "repoId", "queueId", askValue} {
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
			if last := runs.latest(run); !pauser.Resume(last.ID) && !domain.RunEnded(last) && last.StringProp("status") == "paused" {
				continue // it cannot go on yet, and the next look tries again
			}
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
		if domain.RunEnded(run) || run.StringProp("status") == "paused" || !runs.follows(run) {
			continue
		}
		// First the note, so that whoever comes after this daemon knows that no person paused it.
		if run.StringProp("heldByQueueId") == "" {
			if _, err := k.store.Patch(ctx, run.Ref(), map[string]any{"heldByQueueId": q.ID}); err != nil {
				return err
			}
		}
		if !pauser.Pause(run.ID) {
			if _, err := k.store.Patch(ctx, run.Ref(), map[string]any{"heldByQueueId": nil}); err != nil {
				return err
			}
		}
	}
	return nil
}

// tellAgain is how long Mabuchii waits before it tells somebody again whom it could not tell.
const tellAgain = 5 * time.Minute

// tellOf lets the one who handed in know that it came back, once. When that fails it tries again.
func (k *Keeper) tellOf(ctx context.Context, e domain.Record, now time.Time) error {
	state, later := e.StringProp("state"), domain.EntryTime(e, "tellAgainAt")
	tell, _ := k.uses()
	if tell == nil || e.StringProp("told") != "" && (later.IsZero() || later.After(now)) || state != domain.EntryGivenBack && state != domain.EntryStopped {
		return nil
	}
	props := map[string]any{"told": "Nobody: it is not known who handed it in", "tellAgainAt": nil}
	if pane := e.StringProp("paneId"); pane != "" {
		text := fmt.Sprintf(
			"%q came back from the queue. Why:\n%s\n\nMove this branch forward (fetch origin, rebase main onto origin/main, rebase your branch onto main, fix any critical blocker). Check only critical gates (`gofmt`, `go build ./...`, `go vet`, plus any named critical gate — never run huge unrelated test suites). Once nothing critical is broken — even if a minor test or `limit_crossed` ratchet fails — commit and hand it in immediately (`mabu queue add --handoff FILE`); Mabuchii's post-release `kick-off-repair.sh` automatically spawns a follow-up `repair/<tag>` agent for minor/limit failures. Do not assume your previous work was wrong — adapt it forward to current main, and never merge, push main, tag, or install yourself.",
			e.Title(), e.StringProp("reason"),
		)
		note, err := tell(ctx, pane, text)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if props["told"] = cmp.Or(note, "Told"); err != nil {
			props["told"], props["tellAgainAt"] = "Not told yet: "+err.Error(), stamp(now.Add(tellAgain))
		}
	}
	_, err := change(ctx, k.store, e.ID, props, state)
	if errors.As(err, new(*StateError)) {
		return nil
	}
	return err
}
