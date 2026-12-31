package daemon

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/o-agentkit/transcript"
)

// recentHook is how long an answer of a hook keeps its status against the screen.
const recentHook = 5 * time.Second

// updateTurn brings the newest turn of a pane up to date with how the pane is. What the
// screen shows is only written when the agent stands still, because every write keeps a copy
// of the whole turn, and only when the agent itself did not give the answer.
func (s *Server) updateTurn(ctx context.Context, info mux.PaneInfo, plainText string) {
	// An instantaneous tool command may never change the agent status.
	// Look again when its output settles, even inside the repaint throttle.
	sight := info.Status
	if info.Status == "idle" && info.TermStatus == "quiet" {
		sight += "/quiet"
	}
	if !s.settler.Due(info.ID, sight) {
		return
	}
	look := false
	_, _ = turns.For(s.store).Settle(ctx, info.ID, func(newest map[string]domain.Record) (domain.Record, map[string]any, bool) {
		s.signals.CloseSupersededOpenScreenTurns(ctx, info.ID, info.Harness, newest)
		tr, ok := newest[info.ID]
		if !ok {
			return domain.Record{}, nil, false
		}
		if patch, handled := signals.CommandScreenPatch(tr, info); handled {
			return tr, patch, len(patch) != 0
		}
		patch := s.turnPatch(tr, info, plainText)
		look = s.signals.AwaitText(ctx, tr, info.Harness, info.Status, patch)
		turns.PruneUnchanged(tr, patch)
		if len(patch) == 0 {
			return tr, nil, false
		}
		if onlyRepainted(tr, info, patch) {
			patch["updatedAt"] = tr.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		return tr, patch, true
	})
	if look {
		s.settler.Later(info.ID)
	}
}

// onlyRepainted reports whether a finished turn has nothing new although its pane looked busy for a
// moment: some tools draw their screen again each minute. That is no news of the turn, so updatedAt
// stays, or whatever waits for a change would look at the turn each time, for ever. An agent that
// really went on wrote to its conversation, changed the answer, or a hook says so.
func onlyRepainted(turn domain.Record, info mux.PaneInfo, patch map[string]any) bool {
	_, status := patch["status"]
	return status && len(patch) == 1 && domain.TurnIsWhole(turn) && (info.Status == "running" || info.Status == "idle") &&
		!transcript.LastWrite(turn.StringProp("harness"), turn.StringProp("transcriptPath")).After(turn.UpdatedAt)
}

func (s *Server) turnPatch(tr domain.Record, info mux.PaneInfo, plainText string) map[string]any {
	status := tr.StringProp("status")
	holdsAnswer, holdsStatus := signals.HookHolds(tr)
	next := domain.TurnStatus(status, info.Status, info.ExitCode)
	if info.Status != "exited" && (holdsStatus || holdsAnswer &&
		s.signals.HasRecentHook(info.ID, recentHook) && (status == "done" || status == "failed")) {
		next = status
	}
	patch := map[string]any{"status": next}
	if !holdsAnswer && info.Status != "running" {
		if cleaned := signals.CleanTerminalCapture(plainText, 12); cleaned != "" {
			patch["response"], patch["captureSource"] = cleaned, domain.FromScreen
		}
	}
	return patch
}
