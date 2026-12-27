package store

import (
	"context"

	"bright/internal/domain"
)

func coordinationSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.CoordinationPageSetting: {
			"title": "Coordination Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show Coordination (who works on what in a repo) as a tab of the Work page. While the Work page is off: in the page picker and the page pins.",
		},
		domain.DirtyPageSetting: {
			"title": "Dirty Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show Dirty (unsaved work: files that are not saved in a commit, in all worktrees) as a tab of the Work page, and beside Work in the list of pages how many of them nobody is working on.",
		},
		domain.DirtyOnRecordsSetting: {
			"title": "Dirty Files on Record Pages", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the dirty files (not saved in a commit) on the pages of worktrees, repos, lanes and panes.",
		},
		domain.WorkPageSetting: {
			"title": "Work Page", "value": true, "valueType": "bool", "category": "display",
			"description": "One Work page (g u) with tabs for Coordination, Dirty, Worktrees and Repos. Off: g u opens Coordination alone, without tabs.",
		},
	}
}

// coordinationNounProps are the facts that Coordination needs and lanes and repos did not have.
func coordinationNounProps() map[string][]map[string]any {
	return map[string][]map[string]any{
		"lane": {
			{"name": "files", "type": string(domain.PropText)},
			{"name": "waitingFor", "type": string(domain.PropString)},
		},
		"repo": {
			{"name": domain.ReleasePaneProp, "type": string(domain.PropRef), "targetKind": "pane"},
			{"name": domain.ReleaseSinceProp, "type": string(domain.PropDateTime)},
			{"name": domain.ReleaseVersionProp, "type": string(domain.PropString)},
		},
	}
}

// lateNounProps are all properties that newer versions add to nouns of an older database.
func lateNounProps() map[string][]map[string]any {
	all := gitNounProps()
	for _, more := range []map[string][]map[string]any{coordinationNounProps(), homeNounProps(), pageNewsProps(), offLimitsNounProps(), helperProgramProps(), tagNounProps(), fieldsInFiles()} {
		for noun, specs := range more {
			all[noun] = append(all[noun], specs...)
		}
	}
	return all
}

// offerFilterModeWhereItWorks updates the saved ctrl+r and m keys of an older database: they were
// offered in every dialog and search (or only when overlayOpen), also where no filter mode is used.
// A guard that the user changed stays.
func offerFilterModeWhereItWorks(ctx context.Context, s *Store) error {
	for id, oldGuards := range map[string][]string{
		"bind.modal.filter_mode.insert":   {"overlayOpen || filtering", "overlayOpen"},
		"bind.filter.mode.normal":         {"filtering"},
		"bind.modal.filter_mode.picker":   {"overlayOpen"},
		"bind.modal.filter_mode.picker_m": {"overlayOpen"},
	} {
		rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: id})
		if err != nil || !rec.BoolProp("builtin") {
			continue
		}
		when := rec.StringProp("when")
		for _, was := range oldGuards {
			if when == was {
				if _, err := s.SetProperty(ctx, rec.Ref(), "when", "filterByMode"); lockedOut(err) != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// respectFocusedDotOnPaneAttach updates the saved builtin `spec.pane.attach` guard
// from an older database so pressing enter on a focused dot opens the dot instead of
// attaching the pane. Any user-edited guard is preserved.
func respectFocusedDotOnPaneAttach(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.pane.attach"})
	if err == nil && rec.BoolProp("builtin") && rec.StringProp("when") == "focusedKind==pane" {
		_, err = s.SetProperty(ctx, rec.Ref(), "when", "focusedKind==pane && !dotFocused")
		return lockedOut(err)
	}
	return nil
}

// hideCleanupOnWorkTabs updates the saved x key of an older database: the Dirty, Worktrees
// and Repos tabs only read, so they must not offer it. A guard that the user changed stays.
func hideCleanupOnWorkTabs(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.worktree.cleanup"})
	const first, second = "focusedKind==worktree", "focusedKind==worktree && page!=worktrees && page!=repos"
	if when := rec.StringProp("when"); err == nil && rec.BoolProp("builtin") && (when == first || when == second) {
		_, err = s.SetProperty(ctx, rec.Ref(), "when", second+" && page!=dirty")
		return lockedOut(err)
	}
	return nil
}
