package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/store"
)

// bulkArchiveOrder are the targets with everything below them that goes along, each once and the
// deepest first. lanes and tasks give the active records, and are asked only when there is such a
// target; no tasks means that their subtasks stay.
func bulkArchiveOrder(targets []domain.Record, lanes, tasks func() []domain.Record) []domain.Record {
	var (
		order  []domain.Record
		forest *domain.LaneForest
		active []domain.Record
		asked  bool
		seen   = map[domain.Ref]bool{}
	)
	for _, rec := range targets {
		var tree []domain.Record
		switch rec.Kind {
		case "lane":
			if forest == nil {
				f := domain.BuildLaneForest(lanes())
				forest = &f
			}
			tree = forest.PostOrder(rec.ID)
		case "task":
			if !asked {
				active, asked = tasks(), true
			}
			tree = domain.TaskSubtreePostOrder(active, rec.ID, nil)
		}
		if len(tree) == 0 {
			tree = []domain.Record{rec}
		}
		for _, one := range tree {
			if !seen[one.Ref()] {
				seen[one.Ref()] = true
				order = append(order, one)
			}
		}
	}
	return order
}

// bulkArchive archives the targets in one transaction, so that it takes one turn at the database
// and one undo. Panes come after that one by one, because their terminals have to be closed. An
// error means that nothing was archived.
func (d *Dispatcher) bulkArchive(ctx context.Context, targets []domain.Record, clearMarks bool) (updated []string, failed []BulkError, err error) {
	var together, alone []domain.Record
	for _, rec := range targets {
		if rec.Kind == "pane" {
			alone = append(alone, rec)
		} else {
			together = append(together, rec)
		}
	}
	order := bulkArchiveOrder(together,
		func() []domain.Record {
			lanes, listErr := d.store.List(ctx, domain.Query{Kind: "lane"})
			err = errors.Join(err, listErr)
			return slices.DeleteFunc(lanes, func(l domain.Record) bool { return l.BoolProp("archived") })
		},
		func() []domain.Record {
			if !d.taskCascadeArchiveEnabled(ctx) {
				return nil
			}
			active, _, listErr := d.loadActiveTasks(ctx)
			err = errors.Join(err, listErr)
			return active
		})
	if err != nil {
		return nil, nil, err
	}
	refs := make([]domain.Ref, len(order))
	for i, rec := range order {
		refs[i] = rec.Ref()
	}
	switch _, err := d.store.ArchiveBatch(ctx, refs); {
	case errors.Is(err, store.ErrWriteGated): // a named record of a noun that nobody can archive takes no other with it
		alone, together = targets, nil
	case err != nil:
		return nil, nil, err
	}
	done := together
	for _, rec := range alone {
		if _, err := d.Execute(ctx, "record.delete", map[string]any{"kind": rec.Kind, "id": rec.ID, "permanent": false}); err != nil {
			failed = append(failed, BulkError{Ref: rec.Ref().String(), Error: err.Error()})
			continue
		}
		done = append(done, rec)
	}
	// Nobody lists the marks of what is archived, so one that stays does no harm. That they go only
	// follows from the archiving: they are no steps of their own for undo.
	quiet := store.Automatic(ctx)
	for _, rec := range done {
		if clearMarks && rec.BoolProp("marked") {
			_, _ = d.store.SetProperty(quiet, rec.Ref(), "marked", false)
		}
		updated = append(updated, rec.Ref().String())
	}
	return updated, failed, nil
}

// forecastBulkArchive leaves out panes, because that closes their terminals. The action gets the
// records by name: what is marked later is not archived with them.
func forecastBulkArchive(now shownNow, args map[string]any) (Forecast, bool) {
	var targets []domain.Record
	if raw, has := args["refs"]; has && domain.FormatValue(raw) != "" {
		for _, ref := range parseRefListArg(raw) {
			rec, ok := now.Record(ref)
			if !ok {
				return Forecast{}, false
			}
			targets = append(targets, rec)
		}
	} else {
		targets = now.marked(strings.TrimSpace(strArg(args, "kind")))
	}
	if slices.ContainsFunc(targets, func(rec domain.Record) bool { return rec.Kind == "pane" }) {
		return Forecast{}, false
	}
	order := bulkArchiveOrder(targets,
		func() []domain.Record { return now.List("lane") },
		func() []domain.Record {
			if !now.on("task.cascade_archive") {
				return nil
			}
			return slices.Clone(now.List("task"))
		})
	named, refs := map[domain.Ref]bool{}, make([]string, 0, len(targets))
	for _, rec := range targets {
		if !named[rec.Ref()] {
			named[rec.Ref()] = true
			refs = append(refs, rec.Ref().String())
		}
	}
	unmark := boolArg(args, "clearMarks", true)
	change := now.archiving(order, func(rec domain.Record) bool { return unmark && named[rec.Ref()] && rec.BoolProp("marked") })
	return Forecast{
		change: change, args: map[string]any{"refs": refs, "clearMarks": unmark},
		did: fmt.Sprintf("Archived %d %s", len(refs), pluralNoun(len(refs), "record", "records")) + andMore(len(order)-len(refs)),
	}, true
}

// marked are the marked records of a noun, or of all.
func (n shownNow) marked(kind string) []domain.Record {
	return n.from.List(domain.Query{Kind: kind, Filters: map[string]string{"marked": "true"}})
}

// archiving is the change of many records at once. Nobody is asked whether one of them still is
// what it was: the action archives it either way.
func (n shownNow) archiving(records []domain.Record, unmark func(domain.Record) bool) (change optimistic.Change) {
	at := n.at.UTC().Format(time.RFC3339)
	for _, rec := range records {
		set := map[string]any{"archived": true, "archivedAt": at}
		if unmark(rec) {
			set["marked"] = false
		}
		change = change.Follow(rec, set)
	}
	return change
}

// forecastLaneArchive is false when there is nothing to archive: the action says why.
func forecastLaneArchive(now shownNow, args map[string]any) (Forecast, bool) {
	policy := domain.LaneArchivePolicy{AllowCancelled: domain.Truthy(args["includeCancelled"])}
	forest := domain.BuildLaneForest(now.List("lane"))
	trees := forest.ArchivableTrees(policy)
	one := laneToArchive(args)
	if one != "" {
		tree, ok := forest.TreeFor(one)
		if !ok || !tree.Archivable(policy) {
			return Forecast{}, false
		}
		trees = []domain.LaneTree{tree}
	}
	if len(trees) == 0 {
		return Forecast{}, false
	}
	var lanes []domain.Record
	for _, tree := range trees {
		lanes = append(lanes, forest.PostOrder(tree.Root().ID)...)
	}
	did := archivedTreesText(len(trees), len(lanes))
	if one != "" {
		did = archivedTreeText(laneDisplayTitle(trees[0].Root()), len(lanes))
	}
	return Forecast{change: now.archiving(lanes, func(domain.Record) bool { return false }), args: args, did: did}, true
}
