package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

// seedTagPrograms gives the first tags something to do, once. A tag that is there already keeps
// what it says.
func seedTagPrograms(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "programmable-tags-v1", "Tags That Do Something", "1", func() (int, error) {
		n := 0
		for id, props := range map[string]map[string]any{
			"tag-agy":  {"name": "agy", "color": "violet", "description": "Agents for this start with Antigravity", domain.TagProfile: "agy-neon"},
			"tag-neon": {"name": "neon", "color": "cyan", "description": "Agents for this start with Antigravity Neon", domain.TagProfile: "agy-neon"},
			"tag-ask": {
				"name": "ask", "color": "amber", "description": "Also saves the text under My Questions",
				domain.TagWorksOn: "task,checklist_item", domain.TagMakes: "question",
				domain.TagMakesWith:  map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open"},
				domain.TagSpawnsPane: true,
			},
		} {
			added, err := s.addTagProgram(ctx, id, props)
			if err != nil {
				return n, err
			}
			n += added
		}
		return n, nil
	})
	return err
}

func (s *Store) addTagProgram(ctx context.Context, id string, props map[string]any) (int, error) {
	rec, err := s.Get(ctx, domain.Ref{Kind: "tag", ID: id})
	if errors.Is(err, ErrNotFound) {
		_, err = s.Create(ctx, "tag", id, props)
		return 1, err
	}
	if err != nil {
		return 0, err
	}
	missing := map[string]any{}
	for key, value := range props {
		if _, has := rec.Prop(key); !has {
			missing[key] = value
		}
	}
	if len(missing) == 0 {
		return 0, nil
	}
	_, err = s.Patch(ctx, rec.Ref(), missing)
	return 1, err
}
