package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// readLocked reads with the connection that writes, as whoever writes a record needs it.
func (s *Store) readLocked(ctx context.Context, ref domain.Ref) (rec domain.Record, stored string, err error) {
	db, err := s.openDBLocked()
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
	if err := refuseSideNouns(ref.Kind); err != nil {
		return domain.Record{}, err
	}
	tagged := s.readTagsOfPatch(ctx, ref, patch)
	patch = tagged.write()
	if err := s.guardChange(ctx, ref, patch); err != nil {
		return domain.Record{}, err
	}
	for range 50 {
		after, err := s.tryPatch(ctx, ref, patch, tagged.names(), check)
		if !errors.Is(err, errChanged) {
			if err == nil {
				s.makeByTags(ctx, tagged, after)
			}
			return after, err
		}
	}
	return domain.Record{}, fmt.Errorf("%s: %w", ref, errChanged)
}

// setCore changes what every record has: its id, its noun and its dates.
func setCore(rec *domain.Record, key string, value any) error {
	text, _ := value.(string)
	text = strings.TrimSpace(text)
	switch key {
	case "id", "kind":
		if text == "" {
			return fmt.Errorf("%s: a record cannot be without it", key)
		}
		if key == "id" {
			rec.ID = text
		} else {
			rec.Kind = text
		}
	case "createdAt", "updatedAt":
		at, given := value.(time.Time)
		if !given {
			var err error
			if at, err = time.Parse(time.RFC3339, text); err != nil {
				return fmt.Errorf("%s: %q is no time such as 2026-01-31T09:00:00Z", key, domain.FormatValue(value))
			}
		}
		if key == "createdAt" {
			rec.CreatedAt = at.UTC()
		} else {
			rec.UpdatedAt = at.UTC()
		}
	}
	return nil
}

// errChanged means that another process changed the record after it was read.
var errChanged = errors.New("the record keeps changing, try again")

func (s *Store) tryPatch(ctx context.Context, ref domain.Ref, patch map[string]any, inlineTags []string, check func(domain.Record) error) (domain.Record, error) {
	s.mu.Lock()
	before, stored, err := s.readLocked(ctx, ref)
	if err == nil && check != nil {
		err = check(before)
	}
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	after := before.Clone()
	now := time.Now().UTC()
	after.UpdatedAt = now
	dated := false

	for k, v := range patch {
		switch {
		case domain.IsCoreProperty(k):
			if err := setCore(&after, k, v); err != nil {
				s.mu.Unlock()
				return domain.Record{}, err
			}
			dated = dated || k == "updatedAt"
		case v == nil:
			delete(after.Props, k)
		default:
			after.Props[k] = v
		}
	}
	if err := refuseSideNouns(after.Kind); err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	if after.Kind == "task" {
		normalizePatchedTaskProps(before, patch, after.Props)
		stampTaskCompletedAt(before.Kind == "task" && before.StringProp("status") == "done", patch, after.Props, now)
	}
	stampSetBy(after.Kind, before.Props, patch, after.Props)
	stampPageNews(ctx, after.Kind, before.Props, patch, after.Props, now)
	keepOldTopicName(before, after)
	applyInlineAutoTagsToProps(after.Props, inlineTags)
	s.redactPropsLocked(ctx, after.Kind, after.Props)

	raw, err := json.Marshal(after.Props)
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}

	changed, err := changedProps(stored, string(raw))
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	if len(changed) == 0 && after.Ref() == before.Ref() && after.CreatedAt.Equal(before.CreatedAt) &&
		(!dated || after.UpdatedAt.Equal(before.UpdatedAt)) {
		s.mu.Unlock()
		return before, nil // nothing changed, so there is nothing to write
	}
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	if after.Ref() != before.Ref() {
		var exists bool
		if qerr := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)`, after.Kind, after.ID).Scan(&exists); qerr != nil {
			s.mu.Unlock()
			return domain.Record{}, qerr
		}
		if exists {
			s.mu.Unlock()
			return domain.Record{}, fmt.Errorf("%w: %s", ErrAlreadyExists, after.Ref())
		}
	}
	if after.Ref() == before.Ref() {
		after.Epoch = s.moveEpochLocked(wrote(after.Ref()))
	} else {
		after.Epoch = s.moveEpochLocked(replaced(before.Ref()), replaced(after.Ref()))
	}

	rule := s.historyRuleLocked(ctx, after.Kind)
	entry := rule.entry(before, after, changed)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE records SET kind=?, id=?, props_json=?, created_at=?, updated_at=?, epoch=? WHERE kind=? AND id=? AND props_json=?`,
		after.Kind, after.ID, string(raw), after.CreatedAt.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano), after.Epoch,
		before.Kind, before.ID, stored,
	)
	if err != nil {
		if after.Ref() != before.Ref() && isUniqueConstraint(err) {
			err = fmt.Errorf("%w: %s", ErrAlreadyExists, after.Ref())
		}
	} else if n, _ := res.RowsAffected(); n == 0 {
		err = errChanged
	}
	if err == nil && after.Ref() != before.Ref() {
		_, err = cascadeRelationsTx(ctx, tx, before.Ref(), after.Ref())
	}
	if err == nil {
		err = syncRefRelationsTx(ctx, tx, after, rule.noun(), now)
	}
	var links []domain.Event
	if err == nil {
		links, err = s.linkStepTx(ctx, tx, before, after)
	}
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, err
	}
	ev, err := s.logUpdateTx(ctx, tx, before, after, entry)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	s.mu.Unlock()

	s.notify(ev)
	for _, link := range links {
		s.notify(link)
	}
	return after.Clone(), nil
}
