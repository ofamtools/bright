package queue

import (
	"cmp"
	"context"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// runBook is what the saved runs say about the queues. A run is found by the values it was
// started with, so that a start is known also when the daemon ended right after it.
type runBook struct {
	byID     map[string]domain.Record
	next     map[string]string          // the run that goes on for this one
	forEntry map[string][]domain.Record // that make an entry ready, the newest last
	forQueue map[string][]domain.Record // that a queue started, the newest last
	followed []string                   // that the engine is busy with
	knows    bool                       // whether the engine can say it
	left     map[string]bool            // of which the engine said that nothing goes on with them
	now      time.Time
}

func readRuns(ctx context.Context, st *store.Store, followed []string, knows bool, left map[string]bool, now time.Time) (*runBook, error) {
	all, err := st.List(ctx, domain.Query{Kind: "run", IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	b := &runBook{byID: map[string]domain.Record{}, next: map[string]string{}, forEntry: map[string][]domain.Record{}, forQueue: map[string][]domain.Record{}, followed: followed, knows: knows, left: left, now: now}
	slices.SortFunc(all, func(a, c domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(c.CreatedAt), cmp.Compare(a.ID, c.ID))
	})
	for _, r := range all {
		b.byID[r.ID] = r
	}
	for _, r := range all {
		if from := r.StringProp("goesOnFrom"); from != "" {
			b.next[from] = r.ID
			if _, there := b.byID[from]; there {
				continue // counts as the one it goes on for
			}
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

// latest is the run that goes on for this one now, or the run itself.
func (b *runBook) latest(run domain.Record) domain.Record {
	for range len(b.byID) {
		next, ok := b.byID[b.next[run.ID]]
		if !ok {
			break
		}
		run = next
	}
	return run
}

// byName is the run with an ID as it is now, or the one that goes on for it.
func (b *runBook) byName(id string) (domain.Record, bool) {
	run, ok := b.byID[id]
	return b.latest(run), ok
}

// makes is the run that makes an entry ready since the last time that was asked for.
func (b *runBook) makes(entry domain.Record) (domain.Record, bool) {
	runs := b.forEntry[entry.ID]
	if len(runs) == 0 || runs[len(runs)-1].CreatedAt.Before(domain.EntryTime(entry, "askedAt")) {
		return domain.Record{}, false
	}
	return b.latest(runs[len(runs)-1]), true
}

// started is the last start of a queue: the run as it is now, and when the first one began.
func (b *runBook) started(queueID string) (run domain.Record, since time.Time, ok bool) {
	runs := b.forQueue[queueID]
	if len(runs) == 0 {
		return run, since, false
	}
	first := runs[len(runs)-1]
	return b.latest(first), first.CreatedAt, true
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
