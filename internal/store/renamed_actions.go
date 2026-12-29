package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// actionNamingProps are the properties that name an action, at any depth: in bindings,
// schedules, rules, tags, pipeline and verb steps, menus and the like.
var actionNamingProps = []string{"action", "actionId", "actions", "defaultAction", "onCompleteAction"}

// historyKinds say what has happened. They keep the ID an action had then.
var historyKinds = []string{"answer", "change", "queue_entry", "release", "release_part", "run", "step_signal", "turn"}

// renameActions moves saved records over to the new ID of each renamed action. The default
// binding becomes the new one and keeps what the owner changed on it. Doing it twice changes
// nothing.
func renameActions(ctx context.Context, s *Store) error {
	ctx = Automatic(ctx)
	for _, r := range catalog.RenamedActions() {
		was := domain.Ref{Kind: "binding", ID: "spec." + r.Was}
		_, err := s.Relink(ctx, was, domain.Ref{Kind: "binding", ID: "spec." + r.Now})
		if errors.Is(err, ErrAlreadyExists) { // the new default binding counts, and one is enough
			err = s.Delete(ctx, was)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := relabelRenamed(ctx, s, r); err != nil {
			return err
		}
		naming, err := s.recordsMentioning(ctx, r.Was)
		if err != nil {
			return err
		}
		for _, rec := range naming {
			if slices.Contains(historyKinds, rec.Kind) {
				continue
			}
			patch := map[string]any{}
			for name, val := range rec.Props {
				if next, changed := renameIn(val, slices.Contains(actionNamingProps, name), r); changed {
					patch[name] = next
				}
			}
			if len(patch) == 0 {
				continue
			}
			if _, err := s.Patch(ctx, rec.Ref(), patch); err != nil {
				return err
			}
		}
	}
	return nil
}

// relabelRenamed gives the default binding the label the action has now. A label that the
// owner changed stays.
func relabelRenamed(ctx context.Context, s *Store, r catalog.RenamedAction) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec." + r.Now})
	if errors.Is(err, ErrNotFound) || err == nil && (r.WasLabel == "" || rec.StringProp("label") != r.WasLabel) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, spec := range catalog.BuiltinActions() {
		if spec.ID == r.Now {
			_, err = s.SetProperty(ctx, rec.Ref(), "label", spec.ShortLabel)
		}
	}
	return err
}

// renameIn replaces the old ID where a value stands under a property that names an action.
func renameIn(val any, naming bool, r catalog.RenamedAction) (any, bool) {
	switch v := val.(type) {
	case string:
		if naming && v == r.Was {
			return r.Now, true
		}
	case []any:
		out, changed := slices.Clone(v), false
		for i, item := range v {
			if next, ok := renameIn(item, naming, r); ok {
				out[i], changed = next, true
			}
		}
		return out, changed
	case map[string]any:
		out, changed := make(map[string]any, len(v)), false
		for name, item := range v {
			next, ok := renameIn(item, naming || slices.Contains(actionNamingProps, name), r)
			if ok {
				changed = true
			} else {
				next = item
			}
			out[name] = next
		}
		return out, changed
	}
	return val, false
}

// recordsMentioning are the records that have the text somewhere in their properties.
func (s *Store) recordsMentioning(ctx context.Context, text string) ([]domain.Record, error) {
	quoted, err := json.Marshal(text)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT kind, id, props_json, created_at, updated_at, epoch FROM records WHERE instr(props_json, ?) > 0`,
		strings.Trim(string(quoted), `"`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Record
	for rows.Next() {
		var kind, id, raw, created, updated string
		var epoch int64
		if err := rows.Scan(&kind, &id, &raw, &created, &updated, &epoch); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(kind, id, raw, created, updated, epoch)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
