package store

import (
	"context"
	"errors"
	"slices"

	"bright/internal/domain"
)

// placeTypes says which properties of the nouns that come with Bright hold a file, and which a
// folder.
func placeTypes() map[string]map[string]domain.PropertyType {
	out := map[string]map[string]domain.PropertyType{}
	add := func(noun, prop string, typ domain.PropertyType) {
		if typ != domain.PropFile && typ != domain.PropDir {
			return
		}
		if out[noun] == nil {
			out[noun] = map[string]domain.PropertyType{}
		}
		out[noun][prop] = typ
	}
	for _, n := range slices.Concat(nounsInFiles(), defaultNouns(), queueNouns(), []domain.NounSchema{fileNoun()}) {
		for _, p := range n.Properties {
			add(n.Kind, p.Name, p.Type)
		}
	}
	for noun, props := range runProperties() {
		for _, p := range props {
			add(noun, p.Name, p.Type)
		}
	}
	for _, p := range turnTextProps() {
		add("turn", domain.FormatValue(p["name"]), domain.PropertyType(domain.FormatValue(p["type"])))
	}
	add("dir", "dirname", domain.PropDir)
	return out
}

// seedPlaceTypes tells the nouns of an older database once which of their paths are files and
// which are folders. A type that the user chose stays.
func seedPlaceTypes(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "place-types-v1", "Paths Are Files or Folders", "1", func() (int, error) {
		changed := 0
		for noun, types := range placeTypes() {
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
				if typ := types[domain.FormatValue(have["name"])]; typ != "" && have["type"] == string(domain.PropPath) {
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
