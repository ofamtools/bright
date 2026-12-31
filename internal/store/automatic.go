package store

import (
	"context"

	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/dispatched"
	"ofam.dev/mabuchii/internal/domain"
)

type automaticKey struct{}

func Automatic(ctx context.Context) context.Context {
	return context.WithValue(callerpane.Without(ctx), automaticKey{}, true)
}
func markAutomatic(ctx context.Context, payload map[string]any) {
	if ctx.Value(automaticKey{}) != nil {
		payload["automatic"] = true
	}
}
func (s *Store) DispatchedParentTask(ctx context.Context, taskID string) (string, bool) {
	if s == nil {
		return "", false
	}
	return dispatched.ParentTask(ctx, s.Get, s.Related, taskID)
}
func IsAutomatic(ev domain.Event) bool { return domain.Truthy(ev.Payload["automatic"]) }

const SetByHand, SetByMabuchii = "hand", "mabuchii"

// setByProps are the properties Mabuchii works out from git, each with the property that says
// who set it last. Mabuchii never overwrites a value set by hand.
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
