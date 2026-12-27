package store

import (
	"context"

	"bright/internal/domain"
)

func artifactSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"signals.coalesce_seconds": {
			"title": "Seconds in Which an Edit Updates a Capture", "value": 15, "valueType": "int", "category": "signals",
			"description": "How long after Bright captured a link, a path or a PR a longer or corrected form of it from the same pane still updates that record. What stood in the input box of a pane has at least 3 minutes. Coalesce Rapid Signal Continuations switches all of it off.",
		},
		"signals.pin_prompt_artifacts": {
			"title":       "Auto-Star & Pin Prompt Artifacts",
			"value":       true,
			"valueType":   "bool",
			"category":    "signals",
			"description": "Automatically star, pin, and attach artifacts (PRs, links, documents, snippets, services) captured from user-submitted prompts to active projects.",
		},
	}
}

// artifactNounProps lists the typed properties added to artifact noun schemas so
// Show, Edit forms, tables, and project/prompt-capture wiring share one universal schema.
func artifactNounProps() map[string][]map[string]any {
	spec := func(name string, kind domain.PropertyType, more ...any) map[string]any {
		m := map[string]any{"name": name, "type": string(kind)}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	common := func() []map[string]any {
		return []map[string]any{
			spec("starred", domain.PropBool, "default", false),
			spec("pinned", domain.PropBool, "default", false),
			spec("projectId", domain.PropRef, "targetKind", "project"),
			spec("fromUserPrompt", domain.PropBool, "default", false),
			spec("captureSource", domain.PropString),
		}
	}
	linkProps := append(common(),
		spec("taskId", domain.PropRef, "targetKind", "task"),
		spec("paneId", domain.PropRef, "targetKind", "pane"),
	)
	prProps := append(common(),
		spec("paneId", domain.PropRef, "targetKind", "pane"),
	)
	return map[string][]map[string]any{
		"document":          common(),
		domain.CodeFileKind: common(),
		"link":              linkProps,
		"pr":                prProps,
		"snippet":           common(),
		"service":           common(),
		"question":          common(),
		"turn":              turnTextProps(),
		"context": {
			spec("starred", domain.PropBool, "default", false),
		},
	}
}

// seedArtifactNounProps non-destructively ensures artifact noun schemas expose
// starred, pinned, projectId, fromUserPrompt, captureSource (and link taskId/paneId)
// on both fresh and pre-existing databases.
func seedArtifactNounProps(ctx context.Context, s *Store) error {
	for noun, specs := range artifactNounProps() {
		rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
		if err != nil {
			continue
		}
		props, ok := rec.Props["properties"].([]any)
		if !ok {
			continue
		}
		schema, have := rec.NounSchema(), len(props)
		for _, spec := range specs {
			if _, has := schema.PropertySpec(spec["name"].(string)); !has {
				props = append(props, spec)
			}
		}
		if len(props) > have {
			if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": props}); err != nil {
				return err
			}
		}
	}
	return nil
}
