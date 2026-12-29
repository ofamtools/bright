package daemon

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// repairSavedStatuses corrects panes and turns that an earlier daemon left open.
// It writes only records that are wrong, so running it again changes nothing.
func (s *Server) repairSavedStatuses(ctx context.Context) error {
	known := map[string]mux.PaneInfo{}
	for _, info := range s.mux.List() {
		known[info.ID] = info
	}

	panes, err := s.store.List(ctx, domain.Query{Kind: "pane", IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, pane := range panes {
		if known[pane.ID].Alive {
			continue
		}
		if domain.UnfinishedStatus(pane.StringProp("runStatus")) {
			if err := s.store.CorrectStatus(ctx, pane, "runStatus", "exited"); err != nil {
				return err
			}
		}
		if pane.StringProp("termStatus") == "active" {
			if err := s.store.CorrectStatus(ctx, pane, "termStatus", "exited"); err != nil {
				return err
			}
		}
	}

	newest, err := s.store.SettleTurns(ctx, "")
	if err != nil {
		return err
	}
	s.signals.CloseSupersededOpenScreenTurns(ctx, "", "", newest)
	for paneID, turn := range newest {
		info, ok := known[paneID]
		status := turn.StringProp("status")
		if !info.Alive {
			s.signals.PaneEnded(ctx, turn)
		}
		if info.Alive || !domain.UnfinishedStatus(status) {
			continue
		}
		if !ok {
			info.ExitCode = -1 // nobody saw how it ended
		}
		if err := s.store.CorrectStatus(ctx, turn, "status", domain.TurnStatus(status, "exited", info.ExitCode)); err != nil {
			return err
		}
	}
	return nil
}
