package store

import (
	"context"
	"slices"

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

// offerFilterModeWhereItWorks migrates legacy filter-mode/register/paste guards and default ctrl+r -> ctrl+m keys, preserving user overrides.
func offerFilterModeWhereItWorks(ctx context.Context, s *Store) error {
	for id, oldGuards := range map[string][]string{
		"bind.modal.filter_mode.insert":   {"overlayOpen || filtering", "overlayOpen"},
		"bind.filter.mode.normal":         {"filtering"},
		"bind.modal.filter_mode.picker":   {"overlayOpen"},
		"bind.modal.filter_mode.picker_m": {"overlayOpen"},
		"bind.register.insert":            {"!filterByMode"},
		"bind.modal.paste.picker":         {"overlayKind==input || overlayKind==form || overlayKind==palette || overlayKind==actions"},
	} {
		rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: id})
		if err != nil || !rec.BoolProp("builtin") {
			continue
		}
		if def, ok := Default(rec.Ref()); ok && slices.Contains(oldGuards, rec.StringProp("when")) {
			if _, err := s.SetProperty(ctx, rec.Ref(), "when", def.When); lockedOut(err) != nil {
				return err
			}
		}
		if id != "bind.modal.filter_mode.picker_m" && rec.StringProp("key") == "ctrl+r" && rec.StringProp("action") == "ui.filter_mode.cycle" {
			if _, err := s.SetProperty(ctx, rec.Ref(), "key", "ctrl+m"); lockedOut(err) != nil {
				return err
			}
		}
	}
	return nil
}

// respectFocusedDotOnPaneAttach updates the saved builtin `spec.pane.attach` guard of an older
// database: enter attaches only to a terminal that is on the screen, and on a focused dot it
// opens the dot. Any user-edited guard is preserved.
func respectFocusedDotOnPaneAttach(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.pane.attach"})
	older := []string{"focusedKind==pane", "!dotFocused", "focusedKind==pane && !dotFocused"}
	if err == nil && rec.BoolProp("builtin") && slices.Contains(older, rec.StringProp("when")) {
		_, err = s.SetProperty(ctx, rec.Ref(), "when", "termVisible && !dotFocused")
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
		_, err = s.SetProperty(ctx, rec.Ref(), "when", "page!=worktrees && page!=repos && page!=dirty")
		return lockedOut(err)
	}
	return nil
}
