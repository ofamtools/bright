package daemon

import (
	"context"
	"os"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/signals"
)

// recentHook is how long an answer of a hook keeps its status against the screen.
const recentHook = 5 * time.Second

// newFollower reads the conversations that agents save, to give turns their whole texts.
func newFollower(ex *signals.Extractor, dbPath string) *signals.Follower {
	home, _ := os.UserHomeDir()
	return signals.NewFollower(ex, signals.HomeOf(dbPath, home))
}

// updateTurn brings the newest turn of a pane up to date with how the pane is. What the
// screen shows is only written when the agent stands still, because every write keeps a copy
// of the whole turn, and only when the agent itself did not give the answer.
func (s *Server) updateTurn(ctx context.Context, info mux.PaneInfo, plainText string) {
	if !s.follower.DueTurn(info.ID, info.Status) {
		return
	}
	unlock := s.signals.LockTurns(info.ID)
	newest, _ := s.store.SettleTurns(ctx, info.ID)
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
			_, _ = s.store.Patch(ctx, tr.Ref(), patch)
		}
	}
	unlock()
	if look {
		s.follower.Look(info.ID, info.Harness)
	}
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
