package store

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// migratePageScopedBindingsToMinorModes non-destructively moves untouched builtin
// page-scoped bindings from legacy `mode: "normal"` into their `minor.page.<id>` mode.
// Any user-edited mode is preserved.
func migratePageScopedBindingsToMinorModes(ctx context.Context, s *Store) error {
	normalBindings, err := s.List(ctx, domain.Query{Kind: "binding", Filters: map[string]string{"mode": "normal"}})
	if err != nil {
		return lockedOut(err)
	}
	if len(normalBindings) == 0 {
		return nil
	}
	byID := make(map[string]domain.Record, len(normalBindings))
	for _, rec := range normalBindings {
		if rec.BoolProp("builtin") && rec.StringProp("mode") == "normal" {
			byID[rec.ID] = rec
		}
	}
	if len(byID) == 0 {
		return nil
	}
	migrate := func(b catalog.DefaultBinding) error {
		if !strings.HasPrefix(b.Mode, "minor.page.") {
			return nil
		}
		rec, ok := byID[b.ID]
		if !ok {
			return nil
		}
		patch := map[string]any{"mode": b.Mode}
		if rec.IntProp("priority") == 10 && b.Priority > 0 && b.Priority != 10 {
			patch["priority"] = b.Priority
		}
		_, err := s.Patch(ctx, rec.Ref(), patch)
		return lockedOut(err)
	}
	for _, b := range catalog.BuiltinBindings() {
		if err := migrate(b); err != nil {
			return err
		}
	}
	for _, spec := range catalog.BuiltinActions() {
		if b, ok := spec.Binding(); ok {
			if err := migrate(b); err != nil {
				return err
			}
		}
	}
	return nil
}
