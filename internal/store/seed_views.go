package store

import (
	"context"
	"maps"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// seedViews installs the built-in views. A copy that still holds what an older version
// seeded is refreshed; a copy that its owner has edited is left alone. A built-in marked
// nounDefault becomes its noun's view for its shape when it is first installed, unless the
// noun already names one.
func seedViews(ctx context.Context, s *Store) error {
	existing, err := s.List(ctx, domain.Query{Kind: "view"})
	if err != nil {
		return err
	}
	byID := make(map[string]domain.Record, len(existing))
	for _, rec := range existing {
		byID[rec.ID] = rec
	}

	var toCreate []seedItem
	for _, v := range catalog.BuiltinViews() {
		props := v.Props()
		props["builtin"], props["seeded"] = true, v.Mark()
		cur, ok := byID[v.ID]
		if !ok {
			toCreate = append(toCreate, seedItem{id: v.ID, props: props})
			continue
		}
		if cur.BoolProp("builtin") && cur.StringProp("seeded") != v.Mark() && catalog.ViewMark(cur.Props) == cur.StringProp("seeded") {
			if _, err := s.Patch(ctx, cur.Ref(), props); err != nil {
				return err
			}
		}
	}
	if len(toCreate) == 0 {
		return nil
	}
	if err := s.ensureBulk(ctx, "view", toCreate); err != nil {
		return err
	}
	for _, item := range toCreate {
		if err := seedNounView(ctx, s, item.id, item.props); err != nil {
			return err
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
