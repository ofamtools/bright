package store

import (
	"context"
	"slices"

	"bright/internal/callerpane"
	"bright/internal/domain"
)

type automaticKey struct{}

// Automatic marks writes as Bright's own bookkeeping: kept in history, skipped by Undo, no pane.
func Automatic(ctx context.Context) context.Context {
	return context.WithValue(callerpane.Without(ctx), automaticKey{}, true)
}

func markAutomatic(ctx context.Context, payload map[string]any) {
	if ctx.Value(automaticKey{}) != nil {
		payload["automatic"] = true
	}
}

func (s *Store) noteUpserted(ctx context.Context, rec domain.Record) {
	nRec, _ := s.Get(ctx, domain.Ref{Kind: "noun", ID: rec.Kind})
	callerpane.NoteUpserted(ctx, s.NounSchema(ctx, nRec), rec)
}

// DispatchedParentTask returns the highest dispatched ancestor task ID for taskID, if any.
func (s *Store) DispatchedParentTask(ctx context.Context, taskID string) (string, bool) {
	if s == nil || taskID == "" {
		return "", false
	}
	all, err := s.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return "", false
	}
	byID := make(map[string]domain.Record, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	return domain.DispatchedAncestor(taskID, byID, func(aid string) bool {
		rels, _ := s.Related(ctx, domain.Ref{Kind: "task", ID: aid}, "")
		return slices.ContainsFunc(rels, func(r domain.Relation) bool {
			return r.From.Kind == "pane" || r.From.Kind == "run" || r.From.Kind == "lane" || r.To.Kind == "pane" || r.To.Kind == "run" || r.To.Kind == "lane"
		})
	})
}

// IsAutomatic reports whether an event came from a write marked with Automatic.
func IsAutomatic(ev domain.Event) bool { return domain.Truthy(ev.Payload["automatic"]) }

// Who set a property that Bright also works out itself.
const (
	SetByHand, SetByBright = "hand", "bright"
)

// setByProps are the properties Bright works out from git, each with the property that says
// who set it last. Bright never overwrites a value set by hand.
var setByProps = map[string]map[string]string{
	"worktree": {"workDone": "workDoneSetBy", "merged": "mergedSetBy"},
	"repo":     {"defaultBranch": "defaultBranchSetBy"},
}

// stampSetBy marks a tracked property as set by hand, unless the write says who set it.
// A form that saves the same value again does not count; clearing the value hands it back.
func stampSetBy(kind string, before, patch, props map[string]any) {
	for prop, by := range setByProps[kind] {
		value, written := patch[prop]
		if _, said := patch[by]; !written || said {
			continue
		}
		if value == nil || value == "" {
			delete(props, by)
		} else if len(patch) == 1 || !canonicalEqual(before[prop], value) {
			props[by] = SetByHand
		}
	}
}
