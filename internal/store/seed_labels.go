package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// renameLabels gives stored key bindings the new name of their action. A label that the owner
// changed stays.
func renameLabels(ctx context.Context, s *Store) error {
	for _, r := range []struct{ id, was, now string }{
		{"spec.pane.switch_workspace", "workspace", "task panes"},
	} {
		ref := domain.Ref{Kind: "binding", ID: r.id}
		if rec, err := s.Get(ctx, ref); err == nil && rec.StringProp("label") == r.was {
			if _, err := s.SetProperty(ctx, ref, "label", r.now); lockedOut(err) != nil {
				return err
			}
		}
	}
	return nil
}
