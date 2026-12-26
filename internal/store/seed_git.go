package store

import (
	"context"
	"slices"

	"bright/internal/domain"
)

// Settings of the automatic git tracking.
const (
	GitTrackSetting   = "git.track_repos"
	GitIgnoreSetting  = "git.ignore_paths"
	GitProjectSetting = "git.create_projects"
)

func gitSettings() map[string]map[string]any {
	return map[string]map[string]any{
		GitTrackSetting: {
			"title": "Track Git Repos", "value": true, "valueType": "bool", "category": "git",
			"description": "Keep a record of each repo and worktree that Bright panes work in, with links to its tasks, lanes and panes.",
		},
		GitIgnoreSetting: {
			"title": "Ignored Git Folders", "value": "", "valueType": "string", "category": "git",
			"description": "Folders whose repos and worktrees are not tracked, separated by commas. Temp, cache and dependency folders are never tracked; put ! before a folder to track it anyway.",
		},
		GitProjectSetting: {
			"title": "Create Projects for Repos", "value": true, "valueType": "bool", "category": "git",
			"description": "Create a project for a newly tracked repo when no project has its folder.",
		},
	}
}

// gitNounProps are the properties git tracking adds to the repo and worktree nouns.
func gitNounProps() map[string][]map[string]any {
	setBy := []string{SetByBright, SetByHand}
	spec := func(name string, kind domain.PropertyType, more ...any) map[string]any {
		m := map[string]any{"name": name, "type": string(kind)}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	return map[string][]map[string]any{
		"repo": {
			spec("defaultBranchSetBy", domain.PropEnum, "options", setBy),
			spec("trackedAt", domain.PropString),
		},
		"worktree": {
			spec("madeForRun", domain.PropRef, "targetKind", "run", "description", "The run that has this worktree for itself. Its commits take everything in it"),
			spec("workDone", domain.PropBool, "default", false),
			spec("workDoneSetBy", domain.PropEnum, "options", setBy),
			spec("merged", domain.PropBool, "default", false),
			spec("mergedSetBy", domain.PropEnum, "options", setBy),
			spec("mergedAt", domain.PropString),
			spec("mergedInto", domain.PropString),
			spec("headCommit", domain.PropString),
			spec("baseCommit", domain.PropString),
			spec("commitsAhead", domain.PropInt),
			spec("dirty", domain.PropBool),
			spec("mainCheckout", domain.PropBool),
			spec("keptCopy", domain.PropText),
			spec("removing", domain.PropJSON),
		},
	}
}

// seedLateDefaults adds what newer versions bring to nouns that an older database already has.
func seedLateDefaults(ctx context.Context, s *Store) error {
	if err := seedProjectColorDefaults(ctx, s); err != nil {
		return err
	}
	if err := seedArtifactNounProps(ctx, s); err != nil {
		return err
	}
	if err := seedChecklists(ctx, s); err != nil {
		return err
	}
	hideCleanupOnWorkTabs(ctx, s)
	offerFilterModeWhereItWorks(ctx, s)
	numbersNameThePlace(ctx, s)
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
	if err := seedPaneQueueProp(ctx, s); err != nil {
		return err
	}
	if err := seedLatestOnly(ctx, s); err != nil {
		return err
	}
	if err := seedMessagesWhenAway(ctx, s); err != nil {
		return err
	}
	if err := seedSummaryTagHelp(ctx, s); err != nil {
		return err
	}
	if err := seedNounHomes(ctx, s); err != nil {
		return err
	}
	return seedChanges(ctx, s)
}
