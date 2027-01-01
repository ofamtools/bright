package daemon

// What the join of subagents reads, kept between joins. Reading all lanes and the turns of each
// child pane every time costs tens of milliseconds in a large store, so only what a change is
// about is read again.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/subagents"
)

// subagentReread is after how long all is read again, for a write that no event told of.
const subagentReread = 30 * time.Second

// subagentRecords holds the records of the join. Zero exported fields.
type subagentRecords struct {
	get  func(context.Context, domain.Ref) (domain.Record, error)
	list func(context.Context, domain.Query) ([]domain.Record, error)

	mu      sync.Mutex // changed only; the rest is used by one join at a time
	changes map[domain.Ref]bool

	read  time.Time
	panes map[string]domain.Record // a zero record: there is none
	lanes []domain.Record          // those that link two panes, with only what links them
	lane  bool                     // lanes were read
	turns map[string]domain.Record // the newest turn by pane; a zero record: there is none
}

func newSubagentRecords(get func(context.Context, domain.Ref) (domain.Record, error), list func(context.Context, domain.Query) ([]domain.Record, error)) *subagentRecords {
	r := &subagentRecords{get: get, list: list, changes: map[domain.Ref]bool{}}
	r.forget()
	return r
}

// changed notes a record to read again. It never waits for a join.
func (r *subagentRecords) changed(ref domain.Ref) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changes[ref] = true
}

func (r *subagentRecords) forget() {
	r.panes, r.turns = map[string]domain.Record{}, map[string]domain.Record{}
	r.lanes, r.lane = nil, false
}

// reader takes in what changed since the last join, and gives the records for the next one.
func (r *subagentRecords) reader(ctx context.Context, now time.Time) subagents.Records {
	r.mu.Lock()
	changes := r.changes
	r.changes = map[domain.Ref]bool{}
	r.mu.Unlock()
	if now.Sub(r.read) >= subagentReread {
		r.forget()
		r.read = now
	}
	for ref := range changes {
		switch ref.Kind {
		case "pane":
			delete(r.panes, ref.ID)
		case "lane":
			r.takeLane(ctx, ref)
		case "turn":
			r.takeTurn(ctx, ref)
		}
	}
	return subagents.ReadRecords(
		func(ref domain.Ref) (domain.Record, bool) { return r.record(ctx, ref) },
		func(q domain.Query) ([]domain.Record, error) { return r.query(ctx, q) })
}

func (r *subagentRecords) record(ctx context.Context, ref domain.Ref) (domain.Record, bool) {
	rec, kept := r.panes[ref.ID]
	if !kept {
		got, err := r.get(ctx, ref)
		if err == nil {
			rec = got
		}
		r.panes[ref.ID] = rec
	}
	return rec, rec.ID != ""
}

// query answers the two queries of the join: all lanes, and the turns of one pane.
func (r *subagentRecords) query(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if q.Kind == "lane" {
		if !r.lane {
			all, err := r.list(ctx, q)
			if err != nil {
				return nil, err
			}
			for _, lane := range all {
				if link, ok := laneLink(lane); ok {
					r.lanes = append(r.lanes, link)
				}
			}
			r.lane = true
		}
		return r.lanes, nil
	}
	paneID := q.Filters["paneId"]
	newest, kept := r.turns[paneID]
	if !kept {
		turns, err := r.list(ctx, q)
		if err != nil {
			return nil, err
		}
		newest = domain.NewestTurns(turns)[paneID]
		r.turns[paneID] = newest
	}
	if newest.ID == "" {
		return nil, nil
	}
	return []domain.Record{newest}, nil
}

// laneLink is what the join reads of a lane; ok is false for one that links no two panes.
func laneLink(lane domain.Record) (domain.Record, bool) {
	parent, child := strings.TrimSpace(lane.StringProp("orchestratorPaneId")), strings.TrimSpace(lane.StringProp("paneId"))
	return domain.Record{Kind: "lane", ID: lane.ID, Props: map[string]any{"orchestratorPaneId": parent, "paneId": child}},
		parent != "" && child != "" && !lane.BoolProp("archived")
}

func (r *subagentRecords) takeLane(ctx context.Context, ref domain.Ref) {
	if !r.lane {
		return
	}
	r.lanes = slices.DeleteFunc(r.lanes, func(l domain.Record) bool { return l.ID == ref.ID })
	if rec, err := r.get(ctx, ref); err == nil {
		if link, ok := laneLink(rec); ok {
			r.lanes = append(r.lanes, link)
		}
	}
}

func (r *subagentRecords) takeTurn(ctx context.Context, ref domain.Ref) {
	rec, err := r.get(ctx, ref)
	gone := err != nil || rec.BoolProp("archived")
	paneID := rec.StringProp("paneId")
	for id, newest := range r.turns {
		// The newest one of a pane went or left it: which is the newest now is read again.
		if newest.ID == ref.ID && (gone || id != paneID) {
			delete(r.turns, id)
		}
	}
	had, kept := r.turns[paneID]
	if gone || !kept {
		return
	}
	if had.ID == "" || had.ID == ref.ID || domain.NewestTurns([]domain.Record{had, rec})[paneID].ID == rec.ID {
		r.turns[paneID] = rec
	}
}
