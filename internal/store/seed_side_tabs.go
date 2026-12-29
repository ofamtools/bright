package store

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// KeepChosen keeps what the owner chose with a key instead of the value of a setting.
func (s *Store) KeepChosen(ctx context.Context, id, chosen string) error {
	ref := domain.Ref{Kind: "setting", ID: id}
	rec, err := s.Get(ctx, ref)
	if err != nil {
		return s.NotSaved(ctx, ref, err)
	}
	_, err = s.Patch(ctx, rec.Ref(), map[string]any{
		"chosen": rec.StringProp("value") + ">" + chosen, "updatedAt": rec.UpdatedAt.Format(time.RFC3339Nano),
	})
	return err
}
