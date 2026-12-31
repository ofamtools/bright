package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

// seedFieldTypes gives the properties that were plain text the form field that says what they
// hold. It does so once, and only for plain text, so another type that the user chose stays.
func seedFieldTypes(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "field-types-v1", "Properties Say What They Hold", "1", func() (int, error) {
		changed := 0
		for noun, types := range cachedBuiltins().all.Types {
			rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
			if errors.Is(err, ErrNotFound) {
				continue // the user removed this noun
			}
			if err != nil {
				return changed, err
			}
			props, _ := rec.Props["properties"].([]any)
			before := changed
			for _, p := range props {
				have, _ := p.(map[string]any)
				was := domain.PropertyType(domain.FormatValue(have["type"]))
				if typ := types[domain.FormatValue(have["name"])]; typ != "" && (was == domain.PropString || was == domain.PropText) {
					have["type"] = string(typ)
					changed++
				}
			}
			if changed == before {
				continue
			}
			if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": props}); err != nil {
				return changed, err
			}
		}
		return changed, nil
	})
	return err
}
