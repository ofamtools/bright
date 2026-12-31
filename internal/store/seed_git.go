package store

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

func gitNounProps() map[string][]map[string]any { return readBuiltinFile("git.json").Fields }

// seedLateDefaults adds what newer versions bring to nouns that an older database already has.
func seedLateDefaults(ctx context.Context, s *Store) error {
	if err := seedProjectColorDefaults(ctx, s); err != nil {
		return err
	}
	for _, update := range []func(context.Context, *Store) error{
		hideCleanupOnWorkTabs,
		offerFilterModeWhereItWorks,
		respectFocusedDotOnPaneAttach,
		migratePageScopedBindingsToMinorModes,
		dropRedundantModeGuards,
		seedNounComposition,
		numbersNameThePlace,
		moveSettingsToTenGroups,
	} {
		if err := update(ctx, s); err != nil {
			return err
		}
	}
	if err := seedDecisions(ctx, s); err != nil {
		return err
	}
	for noun, specs := range lateNounProps() {
		rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
		if err != nil {
			continue
		}
		props, ok := rec.Props["properties"].([]any)
		if !ok {
			continue
		}
		schema, patch, have := rec.NounSchema(), map[string]any{}, len(props)
		for _, spec := range specs {
			if _, has := schema.PropertySpec(spec["name"].(string)); !has {
				props = append(props, spec)
			}
		}
		if len(props) > have {
			patch["properties"] = props
			// The two facts get their own columns, unless the user chose other columns.
			if noun == "worktree" && slices.Equal(schema.Columns, []string{"title", "branch", "status", "repoId", "path"}) {
				patch["columns"] = []string{"title", "branch", "workDone", "merged", "status", "repoId", "path"}
			}
			if _, err := s.Patch(ctx, rec.Ref(), patch); err != nil {
				return err
			}
		}
	}
	if err := seedLatestOnly(ctx, s); err != nil {
		return err
	}
	if err := seedMessagesWhenAway(ctx, s); err != nil {
		return err
	}
	if err := seedSummaryHelp(ctx, s); err != nil {
		return err
	}
	if err := seedNounHomes(ctx, s); err != nil {
		return err
	}
	if err := seedOffLimits(ctx, s); err != nil {
		return err
	}
	if err := seedHelperHelp(ctx, s); err != nil {
		return err
	}
	if err := seedTagPrograms(ctx, s); err != nil {
		return err
	}
	if err := seedCodeFileDefaults(ctx, s); err != nil {
		return err
	}
	if err := seedChanges(ctx, s); err != nil {
		return err
	}
	if err := seedRecordsInFiles(ctx, s); err != nil {
		return err
	}
	return seedFieldTypes(ctx, s)
}
