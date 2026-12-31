package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// readLocked reads with the connection that writes, as whoever writes a record needs it.
func (s *Store) readLocked(ctx context.Context, ref domain.Ref) (rec domain.Record, stored string, err error) {
	db, err := s.writerLocked()
	if err != nil {
		return domain.Record{}, "", err
	}
	return tables{from: db}.read(ctx, ref)
}

// read also returns the properties exactly as they are stored.
func (t tables) read(ctx context.Context, ref domain.Ref) (rec domain.Record, stored string, err error) {
	var createdStr, updatedStr string
	var ep int64
	err = t.QueryRowContext(ctx,
		`SELECT props_json, created_at, updated_at, epoch FROM records WHERE kind = ? AND id = ?`,
		ref.Kind, ref.ID,
	).Scan(&stored, &createdStr, &updatedStr, &ep)
	if errors.Is(err, sql.ErrNoRows) && ref.Kind == "question" {
		return t.read(ctx, domain.Ref{Kind: "decision", ID: ref.ID}) // it may have moved
	}
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Record{}, "", ErrNotFound
	}
	if err != nil {
		return domain.Record{}, "", err
	}
	rec, err = decodeRecord(ref.Kind, ref.ID, stored, createdStr, updatedStr, ep)
	return rec, stored, err
}

// Patch merges updated properties into an existing record.
// Even core metadata ("id", "kind", "createdAt", "updatedAt") is editable through this same path.
// A patch that changes nothing writes nothing, and leaves updatedAt as it is.
func (s *Store) Patch(ctx context.Context, ref domain.Ref, patch map[string]any) (domain.Record, error) {
	return s.PatchIf(ctx, ref, patch, nil)
}

// SetProperty updates a single property on a record.
func (s *Store) SetProperty(ctx context.Context, ref domain.Ref, key string, value any) (domain.Record, error) {
	return s.Patch(ctx, ref, map[string]any{key: value})
}

// PatchIf changes a record only when check accepts it as it is at that moment. Reading, checking
// and writing count as one step, also when several processes do it at the same time.
func (s *Store) PatchIf(ctx context.Context, ref domain.Ref, patch map[string]any, check func(domain.Record) error) (domain.Record, error) {
	change, err := s.preparePatch(ctx, ref, patch)
	if err != nil {
		return domain.Record{}, err
	}
	tagged := change.tags()
	for range 50 {
		after, err := s.tryPatch(ctx, ref, tagged.write(), tagged.names(), check)
		if !errors.Is(err, errChanged) {
			if err == nil {
				askedFor(ctx, after.Ref(), patch).done(after.Ref())
				s.makeByTags(ctx, tagged, after)
			}
			return after, err
		}
	}
	return domain.Record{}, fmt.Errorf("%s: %w", ref, errChanged)
}

// errChanged means that another process changed the record after it was read.
var errChanged = errors.New("the record keeps changing, try again")

func (s *Store) tryPatch(ctx context.Context, ref domain.Ref, patch map[string]any, inlineTags []string, check func(domain.Record) error) (domain.Record, error) {
	s.mu.Lock()
	after, news, err := s.patchLocked(ctx, ref, patch, inlineTags, check)
	s.mu.Unlock()
	if err != nil {
		return domain.Record{}, err
	}
	for _, ev := range news {
		s.notify(ev)
	}
	return after.Clone(), nil
}

// patchLocked is one change of one record, with its place in the history and in the undo tree. It
// is a transaction of its own, or one step of the transaction that several changes share. news are
// the events for notify, once mu is free again and all is saved.
func (s *Store) patchLocked(ctx context.Context, ref domain.Ref, patch map[string]any, inlineTags []string, check func(domain.Record) error) (after domain.Record, news []domain.Event, err error) {
	before, stored, err := s.readLocked(ctx, ref)
	if err != nil {
		return domain.Record{}, nil, err
	}
	asked := askedFor(ctx, before.Ref(), patch)
	if err := asked.accepts(before); err != nil {
		return domain.Record{}, nil, err
	}
	if check != nil {
		if err := check(before); err != nil {
			return domain.Record{}, nil, err
		}
	}
	now := asked.moment(before, time.Now().UTC())
	after, dated, err := optimistic.Patched(before, patch, now)
	if err != nil {
		return domain.Record{}, nil, err
	}
	if err := refuseSideNouns(after.Kind); err != nil {
		return domain.Record{}, nil, err
	}
	stampSetBy(after.Kind, before.Props, patch, after.Props)
	stampPageNews(ctx, after.Kind, before.Props, patch, after.Props, now)
	keepOldTopicName(before, after)
	applyInlineAutoTagsToProps(after.Props, inlineTags)
	s.redactPropsLocked(ctx, after.Kind, after.Props)

	raw, err := json.Marshal(after.Props)
	if err != nil {
		return domain.Record{}, nil, err
	}
	changed, err := changedProps(stored, string(raw))
	if err != nil {
		return domain.Record{}, nil, err
	}
	if len(changed) == 0 && after.Ref() == before.Ref() && after.CreatedAt.Equal(before.CreatedAt) &&
		(!dated || after.UpdatedAt.Equal(before.UpdatedAt)) {
		return before, nil, nil // nothing changed, so there is nothing to write
	}
	db, err := s.writerLocked()
	if err != nil {
		return domain.Record{}, nil, err
	}
	if after.Ref() != before.Ref() {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)`, after.Kind, after.ID).Scan(&exists); err != nil {
			return domain.Record{}, nil, err
		}
		if exists {
			return domain.Record{}, nil, fmt.Errorf("%w: %s", ErrAlreadyExists, after.Ref())
		}
		after.Epoch = s.moveEpochLocked(replaced(before.Ref()), replaced(after.Ref()))
	} else {
		after.Epoch = s.moveEpochLocked(wrote(after.Ref()))
	}

	rule := s.historyRuleLocked(ctx, after.Kind)
	entry, err := updateEntry(ctx, db, rule, before, after, changed)
	if err != nil {
		return domain.Record{}, nil, err
	}
	step, err := s.beginStepLocked(ctx)
	if err != nil {
		return domain.Record{}, nil, err
	}
	news, err = s.savePatchTx(ctx, step.within(), before, after, stored, string(raw), rule.noun(), entry, now)
	if err != nil {
		step.takeBack(ctx)
		return domain.Record{}, nil, err
	}
	if err := step.keep(ctx); err != nil {
		return domain.Record{}, nil, err
	}
	return after, news, nil
}

// savePatchTx writes a changed record, its relations and its place in the history.
func (s *Store) savePatchTx(ctx context.Context, tx *sql.Tx, before, after domain.Record, stored, raw string, noun domain.NounSchema, entry map[string]any, now time.Time) ([]domain.Event, error) {
	res, err := tx.ExecContext(ctx,
		`UPDATE records SET kind=?, id=?, props_json=?, created_at=?, updated_at=?, epoch=? WHERE kind=? AND id=? AND props_json=?`,
		after.Kind, after.ID, raw, after.CreatedAt.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano), after.Epoch,
		before.Kind, before.ID, stored,
	)
	if err != nil {
		if after.Ref() != before.Ref() && isUniqueConstraint(err) {
			err = fmt.Errorf("%w: %s", ErrAlreadyExists, after.Ref())
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errChanged
	}
	if after.Ref() != before.Ref() {
		if _, err := cascadeRelationsTx(ctx, tx, before.Ref(), after.Ref()); err != nil {
			return nil, err
		}
	}
	if err := syncRefRelationsTx(ctx, tx, after, noun, now); err != nil {
		return nil, err
	}
	links, err := s.linkStepTx(ctx, tx, before, after)
	if err != nil {
		return nil, err
	}
	ev, err := s.logUpdateTx(ctx, tx, before, after, entry)
	if err != nil {
		return nil, err
	}
	return append([]domain.Event{ev}, links...), nil
}
