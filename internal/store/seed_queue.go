package store

import (
	"context"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// runsHelp says what the field runs of a pipeline means, and runsHelpOld is how it was said first.
const (
	runsHelp    = "How many at a time. any: as many as are started. one: one of this pipeline. alone: it begins at the first moment when no other pipeline is at work, and the others wait until it is done. While it waits itself, they go on"
	runsHelpOld = "How many at a time: any, one, or alone without any other pipeline"
)

func runProperties() map[string][]domain.PropertySpec {
	return propSpecsFromFields(readBuiltinFile("queue.json").Fields)
}

// seedRunProperties adds them to the saved nouns. It changes nothing else in them.
func seedRunProperties(ctx context.Context, s *Store) error {
	for kind, specs := range runProperties() {
		noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			return err
		}
		have, _ := noun.Props["properties"].([]any)
		all, better := correctRunsHelp(have)
		for _, spec := range specs {
			if _, has := noun.NounSchema().PropertySpec(spec.Name); !has {
				all = append(all, spec)
			}
		}
		if len(have) == 0 || len(all) == len(have) && !better {
			continue
		}
		if _, err := s.Patch(ctx, noun.Ref(), map[string]any{"properties": all}); err != nil {
			return err
		}
	}
	return nil
}

// correctRunsHelp gives the field runs its new help, unless the user wrote another one.
func correctRunsHelp(have []any) (all []any, changed bool) {
	all = slices.Clone(have)
	for i, item := range all {
		if spec, ok := item.(map[string]any); ok && spec["name"] == "runs" && spec["description"] == runsHelpOld {
			spec = maps.Clone(spec)
			spec["description"] = runsHelp
			all[i], changed = spec, true
		}
	}
	return all, changed
}
