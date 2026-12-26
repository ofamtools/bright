package dispatch

import (
	"context"
	"errors"
	"fmt"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func (d *Dispatcher) dispatchPipelineAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	if res, ok, err := d.dispatchPipelineRuns(ctx, actionID, args); ok {
		return res, true, err
	}
	if res, ok, err := d.dispatchPipelineAnswers(ctx, actionID, args); ok {
		return res, true, err
	}
	switch actionID {
	case "step.create", "pipeline.add_step":
		pipeID := strArg(args, "pipelineId")
		if actionID == "pipeline.add_step" && pipeID == "" {
			return Result{}, true, errors.New("pipelineId is required")
		}
		name := strArg(args, "name")
		if name == "" {
			return Result{}, true, errors.New("name is required")
		}
		stepKind := strArg(args, "stepKind")
		if stepKind == "" {
			stepKind = "agent"
		}
		props := map[string]any{
			"name":     name,
			"title":    name,
			"expect":   strArg(args, "expect"),
			"action":   strArg(args, "action"),
			"stepKind": stepKind,
			"harness":  strArg(args, "harness"),
			"prompt":   strArg(args, "prompt"),
			"command":  strArg(args, "command"),
		}
		if set := jsonMapArg(args, "args"); len(set) > 0 { // what the action of the step needs
			props["args"] = set
		}
		rec, err := d.store.Create(ctx, "step", "", props)
		if err != nil {
			return Result{}, true, err
		}
		if pipeID != "" {
			order := intArg(args, "order")
			if order <= 0 {
				if pipeRec, perr := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}); perr == nil {
					existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
					order = (len(existing) + 1) * 10
				} else {
					order = 10
				}
			}
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", rec.Ref(), map[string]any{"order": order})
			return Result{ActionID: actionID, Message: fmt.Sprintf("Added step %s to %s", rec.Title(), pipeID), Done: rec}, true, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created reusable step %s", rec.Title()), Done: rec}, true, nil

	case "pipeline.attach_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, true, errors.New("pipelineId and stepId are required")
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, true, err
		}
		stepRec, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: stepID})
		if err != nil {
			return Result{}, true, err
		}
		order := intArg(args, "order")
		if order <= 0 {
			existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
			order = (len(existing) + 1) * 10
		}
		rel, err := d.store.Relate(ctx, pipeRec.Ref(), "has_step", stepRec.Ref(), map[string]any{"order": order})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached step %s to %s (order=%d)", stepRec.Title(), pipeRec.Title(), order), Done: rel}, true, nil

	case "pipeline.detach_step", "pipeline.remove_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, true, errors.New("pipelineId and stepId are required")
		}
		if err := d.store.Unrelate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", domain.Ref{Kind: "step", ID: stepID}); err != nil {
			return Result{}, true, err
		}
		// A pipeline without links takes the steps that name it, so the name goes too.
		if step, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: stepID}); err == nil && step.StringProp("pipelineId") == pipeID {
			if _, err := d.store.Patch(store.Automatic(ctx), step.Ref(), map[string]any{"pipelineId": nil}); err != nil {
				return Result{}, true, err
			}
		}
		if actionID == "pipeline.remove_step" && boolArg(args, "delete", false) {
			if _, err := d.store.Archive(ctx, domain.Ref{Kind: "step", ID: stepID}); err != nil && !errors.Is(err, store.ErrNotFound) {
				return Result{}, true, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed & archived step %s from %s", stepID, pipeID)}, true, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Detached step %s from %s (step preserved)", stepID, pipeID)}, true, nil

	case "step.move", "pipeline.move_step":
		id := strArg(args, "id")
		if id == "" {
			id = strArg(args, "stepId")
		}
		dir := strArg(args, "direction")
		cur, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		pipeID := strArg(args, "pipelineId")
		if pipeID == "" {
			pipeID = cur.StringProp("pipelineId")
		}
		if pipeID == "" {
			// Infer from first incoming has_step relation.
			rels, _ := d.store.Related(ctx, cur.Ref(), "has_step")
			for _, r := range rels {
				if r.To == cur.Ref() && r.From.Kind == "pipeline" {
					pipeID = r.From.ID
					break
				}
			}
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, true, err
		}
		steps, err := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
		if err != nil {
			return Result{}, true, err
		}
		idx := -1
		for i, s := range steps {
			if s.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return Result{}, true, store.ErrNotFound
		}
		swapIdx := idx - 1
		if dir == "down" {
			swapIdx = idx + 1
		}
		if swapIdx >= 0 && swapIdx < len(steps) {
			steps[idx], steps[swapIdx] = steps[swapIdx], steps[idx]
			for i, s := range steps {
				_, _ = d.store.Relate(ctx, pipeRec.Ref(), "has_step", s.Ref(), map[string]any{"order": (i + 1) * 10})
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Moved step %s %s in %s", cur.Title(), dir, pipeRec.Title())}, true, nil
	}
	return Result{}, false, nil
}
