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
	migrate := func(b catalog.DefaultBinding) error {
		if !strings.HasPrefix(b.Mode, "minor.page.") {
			return nil
		}
		rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: b.ID})
		if err != nil || !rec.BoolProp("builtin") || rec.StringProp("mode") != "normal" {
			return nil
		}
		patch := map[string]any{"mode": b.Mode}
		if rec.IntProp("priority") == 10 && b.Priority > 0 && b.Priority != 10 {
			patch["priority"] = b.Priority
		}
		_, err = s.Patch(ctx, rec.Ref(), patch)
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
