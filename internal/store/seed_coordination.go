package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// lateNounProps are all properties that newer versions add to nouns of an older database.
func lateNounProps() map[string][]map[string]any {
	all := map[string][]map[string]any{}
	for _, more := range []map[string][]map[string]any{pageNewsProps(), offLimitsNounProps(), fieldsInFiles()} {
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
