package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gitwork"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/release"
)

// Releases is the book of the releases, for the daemon that looks after it.
func (d *Dispatcher) Releases() *release.Book { return d.book }

func (d *Dispatcher) dispatchRelease(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, errors.New("store is nil")
	}
	id := strArg(args, "id")
	did := func(rec domain.Record, message string, err error) (Result, error) {
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: rec.Title() + ": " + message, Done: rec}, nil
	}
	switch actionID {
	case "release.open":
		rel, err := d.book.Open(ctx, strArg(args, "repoId"), strArg(args, "queueId"), strArg(args, "version"), strArg(args, "summary"))
		return did(rel, "opened", err)
	case "release.add_part":
		part, err := d.book.AddPart(ctx, id, strArg(args, "entryId"), strArg(args, "branch"), strArg(args, "commit"), intArg(args, "try"), map[string]string{
			"taskId": strArg(args, "taskId"), "laneId": strArg(args, "laneId"), "paneId": strArg(args, "paneId"), "worktreeId": strArg(args, "worktreeId"),
		})
		return did(part, "is in", err)
	case "release.drop_part":
		return Result{ActionID: actionID, Message: "It is not in the record any more"}, d.book.DropPart(ctx, id)
	case "release.set_outcome":
		part, err := d.book.SetOutcome(ctx, id, strArg(args, "outcome"), strArg(args, "reason"))
		return did(part, strings.ReplaceAll(part.StringProp("outcome"), "_", " "), err)
	case "release.take_tag":
		rel, err := d.book.TakeTag(ctx, strArg(args, "repoId"), strArg(args, "tag"))
		return did(rel, "is written down", err)
	case "release.give_up":
		rel, err := d.book.GiveUp(ctx, id, strArg(args, "reason"))
		return did(rel, "given up", err)
	case "record.find_release":
		found, err := d.book.Which(ctx, domain.Ref{Kind: strArg(args, "kind"), ID: id})
		if err != nil {
			return Result{}, err
		}
		if len(found) == 0 {
			return Result{ActionID: actionID, Message: "No release has it", Data: []release.Has{}}, nil
		}
		return Result{ActionID: actionID, Message: "Last in " + found[0].Release, Data: found}, nil
	case "record.why_not_out":
		return d.whyNotOut(ctx, domain.Ref{Kind: strArg(args, "kind"), ID: id})
	case "release.start":
		queueID := strArg(args, "queueId")
		if queueID == "" {
			var err error
			if queueID, err = d.book.QueueOf(ctx, id); err != nil {
				return Result{}, err
			}
		}
		res, err := d.Execute(ctx, "queue.start", map[string]any{"id": queueID})
		res.ActionID = actionID
		return res, err
	case "release.take_over_old":
		n, err := d.book.TakeOver(ctx)
		return Result{ActionID: actionID, Message: fmt.Sprintf("There are %d releases", n), Done: map[string]any{"releases": n}}, err
	}
	return Result{}, fmt.Errorf("unknown release action %q", actionID)
}

// writeMerged writes down what a run put together, and why the rest is left out.
func (d *Dispatcher) writeMerged(ctx context.Context, runID string, set gitwork.MergedSet) {
	why := map[string]string{}
	for _, c := range set.Clashes {
		why[c.Branch] = strings.TrimPrefix(clashText([]gitwork.Clash{c}), c.Branch+" ")
	}
	d.book.Merged(ctx, runID, set.Base, why)
}

// writePushed writes down that a version is out. recs say which repo a folder is of.
func (d *Dispatcher) writePushed(ctx context.Context, runID string, recs *coordination.Records, dir, tag, commit, message string) {
	repo, _, _ := recs.Find(dir)
	d.book.Pushed(ctx, runID, repo.ID, tag, commit, message)
}

// writeInstalled writes down that a step put a program in its place.
func (d *Dispatcher) writeInstalled(ctx context.Context, program string) {
	if run := pipeline.RunOf(ctx); run != "" && canRun(program) == nil {
		d.book.Installed(ctx, run, program)
	}
}
