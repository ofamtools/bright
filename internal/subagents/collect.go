package subagents

import (
	"context"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// Records is where Collect reads: the store, or the loaded pages of a window.
type Records struct {
	record func(domain.Ref) (domain.Record, bool)
	query  func(domain.Query) ([]domain.Record, error)
}

// ReadRecords makes the Records of two ways to read.
func ReadRecords(record func(domain.Ref) (domain.Record, bool), query func(domain.Query) ([]domain.Record, error)) Records {
	return Records{record: record, query: query}
}

// StoredRecords reads a store.
func StoredRecords(ctx context.Context, get func(context.Context, domain.Ref) (domain.Record, error), list func(context.Context, domain.Query) ([]domain.Record, error)) Records {
	return ReadRecords(func(ref domain.Ref) (domain.Record, bool) {
		rec, err := get(ctx, ref)
		return rec, err == nil
	}, func(q domain.Query) ([]domain.Record, error) { return list(ctx, q) })
}

// turnsRead is how many turns of a pane are read to find its newest one: they come by their
// last change, and an older turn can have changed after the newest one.
const turnsRead = 5

// parentProps name the pane above on the record of a pane.
var parentProps = []string{"parentId", "parentPaneId", "orchestratorPaneId"}

// Collect reads the parent links and the turns of the child panes, and joins them.
func Collect(read Records, panes []mux.PaneInfo, own []domain.Subagent, now time.Time, doneFor time.Duration) Output {
	in := Input{Own: own, Panes: panes, Now: now, DoneFor: doneFor,
		Turns: map[string]domain.Record{}, Names: map[string]string{}}
	alive := map[string]bool{}
	for _, p := range panes {
		if p.Alive {
			alive[p.ID] = true
		}
	}
	if len(alive) >= 2 { // a child pane needs a parent
		for id := range alive {
			rec, ok := read.record(domain.Ref{Kind: "pane", ID: id})
			if !ok || rec.BoolProp("archived") {
				continue
			}
			in.Names[id] = rec.Title()
			for _, prop := range parentProps {
				in.Links = append(in.Links, Link{Parent: strings.TrimSpace(rec.StringProp(prop)), Child: id})
			}
		}
		lanes, _ := read.query(domain.Query{Kind: "lane"})
		for _, lane := range lanes {
			in.Links = append(in.Links, Link{
				Parent: strings.TrimSpace(lane.StringProp("orchestratorPaneId")),
				Child:  strings.TrimSpace(lane.StringProp("paneId")),
			})
		}
		for _, l := range in.Links {
			if l.Parent == "" || l.Parent == l.Child || !alive[l.Parent] || !alive[l.Child] {
				continue
			}
			if _, done := in.Turns[l.Child]; done {
				continue
			}
			turns, _ := read.query(domain.Query{Kind: "turn", Filters: map[string]string{"paneId": l.Child}, Limit: turnsRead})
			if newest, ok := domain.NewestTurns(turns)[l.Child]; ok {
				in.Turns[l.Child] = newest
			}
		}
	}
	return Join(in)
}
