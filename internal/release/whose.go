package release

import (
	"cmp"
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// whose finds what a part is for, where the part does not say it: over the links that its other records
// have. Names and titles say nothing.
type whose struct {
	lanes  map[string]domain.Record
	trees  map[string]domain.Record
	ofTree map[string]string // the lane of a worktree, or "" when it has several
	there  func(kind, id string) bool
}

func (b *Book) whose(ctx context.Context) (whose, error) {
	lanes, err := b.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
	if err != nil {
		return whose{}, err
	}
	trees, err := b.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true})
	if err != nil {
		return whose{}, err
	}
	byTree := map[string]string{}
	for _, lane := range lanes {
		if wt := lane.StringProp("worktreeId"); wt != "" {
			if _, two := byTree[wt]; two {
				byTree[wt] = ""
			} else {
				byTree[wt] = lane.ID
			}
		}
	}
	there := func(kind, id string) bool { return b.exists(ctx, kind, id) }
	return whose{lanes: byID(lanes), trees: byID(trees), ofTree: byTree, there: there}, nil
}

func byID(all []domain.Record) map[string]domain.Record {
	out := map[string]domain.Record{}
	for _, rec := range all {
		out[rec.ID] = rec
	}
	return out
}

// missing are the links that a part gets: its lane, and its task. pane is the agent that handed it in,
// when that is now: later the agent can be at work for something else.
func (w whose) missing(part, pane domain.Record) map[string]any {
	wt := w.trees[part.StringProp("worktreeId")]
	if wt.StringProp("branch") != part.StringProp("branch") {
		wt = domain.Record{} // it has another branch now
	}
	lane := cmp.Or(part.StringProp("laneId"), pane.StringProp("laneId"), w.ofTree[wt.ID])
	out := map[string]any{}
	if part.StringProp("laneId") == "" && w.lanes[lane].ID != "" {
		out["laneId"] = lane
	}
	if part.StringProp("taskId") == "" {
		task := cmp.Or(w.taskOf(lane), pane.StringProp("taskId"), wt.StringProp("taskId"))
		if w.there("task", task) {
			out["taskId"] = task
		}
	}
	return out
}

// taskOf is the task of a lane, or of the nearest lane above it that has one.
func (w whose) taskOf(lane string) string {
	for range len(w.lanes) {
		if task := w.lanes[lane].StringProp("taskId"); task != "" || lane == "" {
			return task
		}
		lane = w.lanes[lane].StringProp("parentId")
	}
	return ""
}

// linkNew adds the links that a new part misses.
func (b *Book) linkNew(ctx context.Context, props map[string]any) error {
	part := domain.Record{Props: withoutEmpty(props)}
	if part.StringProp("laneId") != "" && part.StringProp("taskId") != "" {
		return nil
	}
	w, err := b.whose(ctx)
	if err != nil {
		return err
	}
	var pane domain.Record
	if id := part.StringProp("paneId"); b.exists(ctx, "pane", id) {
		if pane, err = b.store.Get(ctx, domain.Ref{Kind: "pane", ID: id}); err != nil {
			return err
		}
	}
	for name, id := range w.missing(part, pane) {
		props[name] = id
	}
	return nil
}

// linkParts gives the parts that are there already the links that they miss. Those that have them stay as
// they are.
func (b *Book) linkParts(ctx context.Context) error {
	w, err := b.whose(ctx)
	if err != nil {
		return err
	}
	parts, err := b.store.List(ctx, domain.Query{Kind: kindPart, IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		links := w.missing(part, domain.Record{})
		if len(links) == 0 {
			continue
		}
		links["updatedAt"] = part.UpdatedAt.Add(1)
		if _, err := b.patch(ctx, part, links); err != nil {
			return err
		}
	}
	return nil
}
