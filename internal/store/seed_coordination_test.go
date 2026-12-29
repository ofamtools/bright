package store

import (
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOlderDatabaseHidesCleanupOnTheWorkTabs(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ref := domain.Ref{Kind: "binding", ID: "spec.worktree.cleanup"}
	for saved, want := range map[string]string{
		"focusedKind==worktree":                                   "focusedKind==worktree && page!=worktrees && page!=repos && page!=dirty",
		"focusedKind==worktree && page!=worktrees && page!=repos": "focusedKind==worktree && page!=worktrees && page!=repos && page!=dirty",
		"focusedKind==mine":                                       "focusedKind==mine",
	} {
		if _, err := s.Upsert(t.Context(), ref.Kind, ref.ID, map[string]any{"key": "x", "action": "worktree.cleanup", "builtin": true, "when": saved}); err != nil {
			t.Fatal(err)
		}
		hideCleanupOnWorkTabs(t.Context(), s)
		if rec, err := s.Get(t.Context(), ref); err != nil || rec.StringProp("when") != want {
			t.Errorf("%q became %q (%v), want %q", saved, rec.StringProp("when"), err, want)
		}
	}
}

func TestSavedFilterModeKeysAreOfferedOnlyWhereAModeFilters(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ref := domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.picker"}
	for saved, want := range map[string]string{"overlayOpen": "filterByMode", "overlayOpen && page==config": "overlayOpen && page==config"} {
		if _, err := s.Upsert(t.Context(), ref.Kind, ref.ID, map[string]any{"key": "ctrl+r", "action": "ui.filter_mode.cycle", "builtin": true, "when": saved}); err != nil {
			t.Fatal(err)
		}
		offerFilterModeWhereItWorks(t.Context(), s)
		if rec, err := s.Get(t.Context(), ref); err != nil || rec.StringProp("when") != want || rec.StringProp("key") != "ctrl+m" {
			t.Errorf("%q became when=%q key=%q (%v), want when=%q key=ctrl+m", saved, rec.StringProp("when"), rec.StringProp("key"), err, want)
		}
	}
	// User-customized key must be preserved.
	if _, err := s.Upsert(t.Context(), ref.Kind, ref.ID, map[string]any{"key": "alt+f", "action": "ui.filter_mode.cycle", "builtin": true, "when": "filterByMode"}); err != nil {
		t.Fatal(err)
	}
	offerFilterModeWhereItWorks(t.Context(), s)
	if rec, err := s.Get(t.Context(), ref); err != nil || rec.StringProp("key") != "alt+f" {
		t.Errorf("custom key became %q (%v), want alt+f", rec.StringProp("key"), err)
	}
}
