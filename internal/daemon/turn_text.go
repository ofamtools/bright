package daemon

import (
	"context"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/signals"
	"bright/internal/transcript"
)

// recentHook is how long an answer of a hook keeps its status against the screen.
const recentHook = 5 * time.Second

// updateTurn brings the newest turn of a pane up to date with how the pane is. What the
// screen shows is only written when the agent stands still, because every write keeps a copy
// of the whole turn, and only when the agent itself did not give the answer.
func (s *Server) updateTurn(ctx context.Context, info mux.PaneInfo, plainText string) {
	if !s.settler.Due(info.ID, info.Status) {
		return
	}
	unlock := s.signals.LockTurns(info.ID)
	newest, _ := s.store.SettleTurns(ctx, info.ID)
	s.signals.CloseSupersededOpenScreenTurns(ctx, info.ID, info.Harness, newest)
	tr, ok := newest[info.ID]
	look := false
	if ok {
		patch := s.turnPatch(tr, info, plainText)
		look = s.signals.AwaitText(ctx, tr, info.Harness, info.Status, patch)
		for key, value := range patch {
			if domain.FormatValue(tr.Props[key]) == domain.FormatValue(value) {
				delete(patch, key)
			}
		}
		if len(patch) > 0 {
			if onlyRepainted(tr, info, patch) {
				patch["updatedAt"] = tr.UpdatedAt.UTC().Format(time.RFC3339Nano)
			}
			_, _ = s.store.Patch(ctx, tr.Ref(), patch)
		}
	}
	unlock()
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
