package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// runBook is what the saved runs say about the queues. A run is found by the values it was
// started with, so that a start is known also when the daemon ended right after it.
type runBook struct {
	byID     map[string]domain.Record
	forEntry map[string][]domain.Record // that make an entry ready, the newest last
	forQueue map[string][]domain.Record // that a queue started, the newest last
	followed []string                   // that the engine is busy with
	one      map[string]bool            // the pipelines that do not run any number at a time
	knows    bool                       // whether the engine can say it
	left     map[string]bool            // of which the engine said that nothing goes on with them
	now      time.Time
}

func readRuns(ctx context.Context, runs, pipelines *store.Kept, followed []string, knows bool, left map[string]bool, now time.Time) (*runBook, error) {
	all, err := runs.All(ctx)
	if err != nil {
		return nil, err
	}
	pipes, err := pipelines.All(ctx)
	if err != nil {
		return nil, err
	}
	one := map[string]bool{}
	for _, p := range pipes {
		one[p.ID] = domain.ReadPipelineFields(p).Runs != domain.RunsAny
	}
	b := &runBook{one: one, byID: map[string]domain.Record{}, forEntry: map[string][]domain.Record{}, forQueue: map[string][]domain.Record{}, followed: followed, knows: knows, left: left, now: now}
	slices.SortFunc(all, func(a, c domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(c.CreatedAt), cmp.Compare(a.ID, c.ID))
	})
	newest := map[string]string{}
	for _, r := range all {
		b.byID[r.ID], newest[r.StringProp("pipelineId")] = r, r.ID
	}
	for _, r := range all {
		if from, there := b.byID[r.StringProp("goesOnFrom")]; there && b.latest(from).ID == b.latest(r).ID {
			continue // counts as the one it goes on for
		}
		if newest[r.StringProp("pipelineId")] != r.ID && b.neverBegan(r) {
			continue // a newer one took its place while it waited: as if it had not been started
		}
		values, _ := r.Props["values"].(map[string]any)
		if id, _ := values["entryId"].(string); id != "" {
			b.forEntry[id] = append(b.forEntry[id], r)
		} else if id, _ := values["queueId"].(string); id != "" {
			b.forQueue[id] = append(b.forQueue[id], r)
		}
	}
	return b, nil
}

// neverBegan is a run that was cancelled while it waited for its turn.
func (b *runBook) neverBegan(r domain.Record) bool {
	return b.one[r.StringProp("pipelineId")] && r.StringProp("status") == "cancelled" && r.StringProp("goesOnAs") == "" &&
		!slices.ContainsFunc(pipeline.ParseStepLogs(r), func(s pipeline.StepResult) bool { return !s.StartedAt.IsZero() })
}

// hasNoTurn is true for a pipeline that runs one at a time while it is at work. Of the runs that
// wait for their turn only the newest is kept, so a queue starts none that would have to wait
// behind another one.
func (b *runBook) hasNoTurn(pipelineID string, starting map[string]string) bool {
	if !b.one[pipelineID] {
		return false
	}
	for _, r := range b.byID {
		if r.StringProp("pipelineId") == pipelineID && b.live(r) {
			return true
		}
	}
	return slices.Contains(slices.Collect(maps.Values(starting)), pipelineID)
}

// heldBy are the runs that a queue paused.
func (b *runBook) heldBy(queueID string) (runs []domain.Record) {
	for _, r := range b.byID {
		if r.StringProp("heldByQueueId") == queueID {
			runs = append(runs, r)
		}
	}
	return runs
}

// latest is the run that goes on for this one now, or the run itself.
func (b *runBook) latest(run domain.Record) domain.Record {
	return domain.RunNow(run, func(id string) (domain.Record, bool) {
		next, ok := b.byID[id]
		return next, ok
	})
}

// byName is the run with an ID as it is now, or the one that goes on for it.
func (b *runBook) byName(id string) (domain.Record, bool) {
	run, ok := b.byID[id]
	return b.latest(run), ok
}

// Values with which the keeper starts a run. Each is the time of a wish, and says to which one the run
// belongs. Only whether it is the same counts, so it does not matter when the clock goes back. A run
// that somebody started by hand has none of them, and there the times have to do.
const (
	askValue   = "askedAt"    // on the entry: it is to be made ready
	offerValue = "offeredAt"  // on the entries that were ready when the queue started
	startValue = "startNowAt" // on the queue: somebody asked for a start
)

func startedFor(run domain.Record, value string) string {
	values, _ := run.Props["values"].(map[string]any)
	at, _ := values[value].(string)
	return at
}

// makes is the run that makes an entry ready since the last time that was asked for.
func (b *runBook) makes(entry domain.Record) (domain.Record, bool) {
	for _, run := range slices.Backward(b.forEntry[entry.ID]) {
		asked := startedFor(run, askValue)
		if asked != "" && asked == entry.StringProp(askValue) || asked == "" && !run.CreatedAt.Before(domain.EntryTime(entry, askValue)) {
			return b.latest(run), true
		}
	}
	return domain.Record{}, false
}

// goesOnIn says of an entry of this queue that is getting ready whether that goes on by itself. Its run
// is at work, or is about to begin: at the next look, or when the one before it is through. A run
// that is paused, or that waits for a person or for its turn, does not count, and neither does a
// place behind such a one.
func (b *runBook) goesOnIn(queue domain.Record) func(entry domain.Record) bool {
	pipe := queue.StringProp("readyPipelineId")
	return func(e domain.Record) bool {
		if run, ok := b.makes(e); ok || pipe == "" {
			return run.StringProp("status") == "running"
		}
		if !b.one[pipe] {
			return true
		}
		for _, r := range b.byID {
			if r.StringProp("pipelineId") == pipe && b.live(r) && r.StringProp("status") != "running" {
				return false
			}
		}
		return true
	}
}

// failedOn is the branch on which a run failed without any entry too, and the commit that it had. The
// step that found it out says so (branch.find_breaking).
func failedOn(run domain.Record) (name, commit string) {
	for _, step := range pipeline.ParseStepLogs(run) {
		if step.Status != "failed" {
			continue
		}
		// The run keeps only the start of what a step gave, so this can end in the middle.
		dec := json.NewDecoder(strings.NewReader(step.Output))
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			continue
		}
		for dec.More() {
			field, err := dec.Token()
			if err != nil {
				break
			}
			if field != "failsOn" {
				if dec.Decode(new(json.RawMessage)) != nil {
					break
				}
				continue
			}
			var on struct{ Name, Commit string }
			if dec.Decode(&on) == nil && on.Name != "" && on.Commit != "" {
				return on.Name, on.Commit
			}
			break
		}
	}
	return "", ""
}

// startOf is a start of a queue.
type startOf struct{ first domain.Record }

// asBegun is the run as it was first, before any restart.
func (s startOf) asBegun() domain.Record { return s.first }

// had is true for an entry that was ready when the queue started.
func (s startOf) had(entry domain.Record) bool {
	if offered := startedFor(s.first, offerValue); offered != "" {
		return offered == entry.StringProp(offerValue)
	}
	return !domain.EntryTime(entry, "readyAt").After(s.first.CreatedAt)
}

// wasAskedFor is true when somebody asked for this start on the queue.
func (s startOf) wasAskedFor(queue domain.Record) bool {
	if startedFor(s.first, offerValue) != "" {
		return startedFor(s.first, startValue) == queue.StringProp(startValue)
	}
	return !s.first.CreatedAt.Before(domain.EntryTime(queue, startValue))
}

// started is the last start of a queue, and its run as it is now.
func (b *runBook) started(queueID string) (run domain.Record, begin startOf, ok bool) {
	runs := b.forQueue[queueID]
	if len(runs) == 0 {
		return run, begin, false
	}
	begin = startOf{first: runs[len(runs)-1]}
	return b.latest(begin.asBegun()), begin, true
}

func (b *runBook) follows(run domain.Record) bool { return slices.Contains(b.followed, run.ID) }

// lost is a run that a stopped daemon left and that nobody goes on with.
func (b *runBook) lost(run domain.Record) bool {
	return !domain.RunEnded(run) && b.left[run.ID] || b.knows && domain.RunLeftBehind(run, b.follows(run), b.now)
}

// unsure is a run that goes on as its record says, while the engine is not busy with it.
func (b *runBook) unsure(run domain.Record) bool {
	return b.knows && b.live(run) && !b.follows(run)
}

func (b *runBook) live(run domain.Record) bool { return !domain.RunEnded(run) && !b.lost(run) }

// trouble says why a run that is over did not pass.
func (b *runBook) trouble(run domain.Record) string {
	if b.lost(run) {
		return "The daemon stopped during " + run.Title() + ", and nothing went on with it"
	}
	return cmp.Or(run.StringProp("summary"), run.Title()+" "+run.StringProp("status"))
}
