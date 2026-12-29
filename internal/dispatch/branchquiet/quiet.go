// Package branchquiet checks whether a worktree folder is quiet enough for a merge,
// identifying blocking panes by title and ID and allowing provably idle shells when configured.
package branchquiet

import (
	"context"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

// BlockMergeOnIdleShell controls whether idle shell panes block branch.bring_in merges.
const BlockMergeOnIdleShell = "git.block_merge_on_idle_shell"

// Check inspects open panes in path and returns an error if a busy agent or blocking shell
// prevents merging, or warnings when a provably idle shell is allowed to pass.
func Check(ctx context.Context, st *store.Store, m mux.Backend, here []domain.Record, caller, path string) ([]string, error) {
	blockIdle := workers.SettingBool(ctx, st, BlockMergeOnIdleShell, false)
	var warnings []string
	for _, pane := range here {
		if pane.ID == caller {
			continue
		}
		if h := pane.StringProp("harness"); h == "" || h == "shell" {
			if !blockIdle && IsIdleShell(m, pane.ID) {
				warnings = append(warnings, fmt.Sprintf("Merged with idle shell %s (%s) open in %s", pane.Title(), pane.ID, path))
				continue
			}
			return nil, fmt.Errorf("nothing is merged, because the shell %s (%s) is open in %s", pane.Title(), pane.ID, path)
		}
		busy, err := MidTurn(ctx, st, pane.ID)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, fmt.Errorf("nothing is merged, because %s (%s) is in the middle of a turn in %s", pane.Title(), pane.ID, path)
		}
	}
	return warnings, nil
}

// IsIdleShell reports whether paneID is a live interactive shell pane with no foreground child process.
func IsIdleShell(m mux.Backend, paneID string) bool {
	if m == nil || paneID == "" {
		return false
	}
	info, ok := m.Get(paneID)
	return ok && info.Alive && info.Shell == mux.ShellPrompt
}

// MidTurn reports whether paneID currently has an active running or working turn.
func MidTurn(ctx context.Context, st *store.Store, paneID string) (bool, error) {
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}})
	if err != nil || len(turns) == 0 {
		return false, err
	}
	last := slices.MaxFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	status := last.StringProp("status")
	return status == "working" || status == "running", nil
}
