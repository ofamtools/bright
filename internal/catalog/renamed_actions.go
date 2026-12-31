package catalog

import (
	_ "embed"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
)

// RenamedAction is an action that had another ID before. The old ID still calls it, and
// saved records that name it are moved over to the new one.
type RenamedAction struct {
	Was string `json:"was"`
	Now string `json:"now"`
	// WasLabel is the old default label of its key binding.
	WasLabel string `json:"wasLabel,omitempty"`
}

//go:embed renamed_actions.json
var renamedActionsJSON []byte

var cachedRenamedActions = sync.OnceValue(func() []RenamedAction {
	rows, probs := defs.DecodeStrict[[]RenamedAction]("renamed_actions.json", renamedActionsJSON)
	if len(probs) > 0 {
		panic(probs[0].Message)
	}
	return rows
})

// RenamedActions returns a copy of the table of renamed actions, oldest first.
func RenamedActions() []RenamedAction {
	return slices.Clone(cachedRenamedActions())
}

// renamedTo is the ID an action has now, or "" when it was never renamed.
func renamedTo(id string) string {
	for _, r := range cachedRenamedActions() {
		if r.Was == id {
			return r.Now
		}
	}
	return ""
}
