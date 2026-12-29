package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

func messageSettings() map[string]map[string]any { return readBuiltinFile("messages.json").Settings }

func addProperties(ctx context.Context, s *Store, noun string, specs []map[string]any) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	props, ok := rec.Props["properties"].([]any)
	if !ok {
		return nil
	}
	have := len(props)
	for _, spec := range specs {
		if _, has := rec.NounSchema().PropertySpec(spec["name"].(string)); !has {
			props = append(props, spec)
		}
	}
	if len(props) == have {
		return nil
	}
	_, err = s.Patch(ctx, rec.Ref(), map[string]any{"properties": props})
	return err
}

// seedMessagesWhenAway moves a database from the first default, ask, to the new one. A setting
// that was ever changed is a choice of the user and stays.
func seedMessagesWhenAway(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "messages-when-away-v1", "Messages Go While You Are Away", "1", func() (int, error) {
		ref := domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}
		rec, err := s.Get(ctx, ref)
		if err != nil || rec.StringProp("value") != domain.QueueAsk {
			return 0, err
		}
		if changed, err := s.wasChanged(ctx, ref); err != nil || changed {
			return 0, err
		}
		help := messageSettings()[domain.MessageQueueSetting]["description"]
		_, err = s.Patch(ctx, ref, map[string]any{"value": domain.QueueAway, "description": help})
		return 1, err
	})
	return err
}

// wasChanged reports whether a record was edited after it was made.
func (s *Store) wasChanged(ctx context.Context, ref domain.Ref) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return false, err
	}
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE ref_kind=? AND ref_id=? AND kind='record.updated'`, ref.Kind, ref.ID).Scan(&n)
	return n > 0, err
}
