package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

func tagPageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.TagProgramsSetting: {
			"title": "Tags Do Something", "value": true, "valueType": "bool", "category": "ui",
			"description": "A tag can fill in values, leave the text it was typed in, choose the profile of an agent, and make another record such as a question. Off: a tag is only a tag, and #!tag stays in the text.",
		},
		domain.TagsPageSetting: {
			"title": "Tags Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Tags page (what each tag does, with the fields of the noun it works on) in the page picker and the page pins. Off: only the palette opens it.",
		},
	}
}

// tagNounProps are the properties that make a tag do something.
func tagNounProps() map[string][]map[string]any {
	return map[string][]map[string]any{
		"tag": {
			{"name": domain.TagStrip, "label": "Leaves the Text", "type": string(domain.PropBool), "default": false, "description": "The tag is taken out of the text when it is saved, and only stays among the tags. #!tag does so for one time with any tag"},
			{"name": domain.TagProfile, "label": "Agent Profile", "type": string(domain.PropRef), "targetKind": "profile", "description": "An agent that starts for a record or a prompt with this tag gets the program and the model of this profile"},
			{"name": domain.TagWorksOn, "label": "Works On", "type": string(domain.PropString), "listOf": "noun", "description": "Nouns, separated by commas, on which the tag does something. Empty: all"},
			{"name": domain.TagFillsIn, "label": "Fills In", "type": string(domain.PropJSON), "description": "Values that a record gets with the tag, by noun and property. Those under * go to each noun that has the property"},
			{"name": domain.TagMakes, "label": "Makes", "type": string(domain.PropRef), "targetKind": "noun", "description": "Makes a record of this noun from the text, once for each record with the tag"},
			{"name": domain.TagMakesWith, "label": "Makes It With", "type": string(domain.PropJSON), "description": "Values of the record that the tag makes"},
		},
	}
}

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
				domain.TagMakesWith: map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open"},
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
