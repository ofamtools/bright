package store

import (
	"context"

	"bright/internal/callerpane"
	"bright/internal/domain"
)

type automaticKey struct{}

// Automatic marks writes made with the returned context as Bright's own bookkeeping. They stay
// in the ledger and in a record's history, but Undo steps over them,
// and they belong to no pane.
func Automatic(ctx context.Context) context.Context {
	return context.WithValue(callerpane.Without(ctx), automaticKey{}, true)
}

func markAutomatic(ctx context.Context, payload map[string]any) {
	if ctx.Value(automaticKey{}) != nil {
		payload["automatic"] = true
	}
}

// IsAutomatic reports whether an event came from a write marked with Automatic.
func IsAutomatic(ev domain.Event) bool { return domain.Truthy(ev.Payload["automatic"]) }

// Who set a property that Bright also works out itself.
const (
	SetByHand   = "hand"
	SetByBright = "bright"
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
