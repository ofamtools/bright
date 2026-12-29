package store

import (
	"context"
	"errors"
	"maps"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// seedViews installs the built-in views. A copy that still holds what an older version
// seeded is refreshed; a copy that its owner has edited is left alone. A built-in marked
// nounDefault becomes its noun's view for its shape when it is first installed, unless the
// noun already names one.
func seedViews(ctx context.Context, s *Store) error {
	for _, v := range catalog.BuiltinViews() {
		ref := domain.Ref{Kind: "view", ID: v.ID}
		props := v.Props()
		props["builtin"], props["seeded"] = true, v.Mark()
		cur, err := s.Get(ctx, ref)
		switch {
		case errors.Is(err, ErrNotFound):
			if _, err := s.Create(ctx, ref.Kind, ref.ID, props); err != nil {
				return err
			}
			if err := seedNounView(ctx, s, v.ID, props); err != nil {
				return err
			}
		case err != nil:
			return err
		case cur.BoolProp("builtin") && cur.StringProp("seeded") != v.Mark() && catalog.ViewMark(cur.Props) == cur.StringProp("seeded"):
			if _, err := s.Patch(ctx, ref, props); err != nil {
				return err
			}
		}
	}
	return nil
}

func seedNounView(ctx context.Context, s *Store, id string, view map[string]any) error {
	kind, _ := view["noun"].(string)
	shape, _ := view["shape"].(string)
	if on, _ := view["nounDefault"].(bool); !on || kind == "" || shape == "" {
		return nil
	}
	noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return nil
	}
	views := map[string]any{}
	if have, ok := noun.Props["views"].(map[string]any); ok {
		views = maps.Clone(have)
	}
	if have, _ := views[shape].(string); have != "" {
		return nil
	}
	if shape == "show" && noun.StringProp("showView") != "" {
		return nil
	}
	views[shape] = id
	patch := map[string]any{"views": views}
	if shape == "show" {
		patch["showView"] = id
	}
	_, err = s.Patch(ctx, noun.Ref(), patch)
	return err
}
