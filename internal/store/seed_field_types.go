package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// seedFieldTypes gives the properties that were plain text the form field that says what they
// hold. It does so once, and only for plain text, so another type that the user chose stays.
func seedFieldTypes(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "field-types-v1", "Properties Say What They Hold", "1", func() (int, error) {
		nouns, err := s.nounMap(ctx)
		if err != nil {
			return 0, err
		}
		changed := 0
		for noun, types := range cachedBuiltins().all.Types {
			rec, ok := nouns[noun]
			if !ok {
				continue // the user removed this noun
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
