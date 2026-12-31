package signals

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// CommandScreenPatch settles commands for tools that do not send a prompt
// or stop hook for them. A stale idle snapshot or a typing echo is not a
// completion. The pane must have produced output and come to rest. A later
// repaint is neither a new turn nor an answer to the command.
func CommandScreenPatch(turn domain.Record, info mux.PaneInfo) (map[string]any, bool) {
	if domain.LocalCommandMarker(turn) == "" || domain.IsShellHarness(info.Harness) || turn.BoolProp("archived") {
		return nil, false
	}
	switch turn.StringProp("status") {
	case "done", "failed":
		return nil, true
	case "working", "running", "answered":
		if info.Status == "idle" {
			if turn.BoolProp(domain.HookOpenProp) || info.Box == mux.BoxTyped || info.Box == mux.BoxUnsure {
				return nil, true
			}
			if info.TermStatus != "quiet" || !info.LastOutput.After(turn.CreatedAt) || info.Unsent != "" {
				return nil, true
			}
			return map[string]any{
				"status": "done", domain.TextStateProp: domain.TextWhole,
				domain.OverByProp: domain.OverByQuiet,
			}, true
		}
	}
	return nil, false
}
