package store

import (
	"path/filepath"
	"testing"

	"bright/internal/domain"
)

func TestOlderDatabaseHidesCleanupOnTheWorkTabs(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ref := domain.Ref{Kind: "binding", ID: "spec.worktree.cleanup"}
	for saved, want := range map[string]string{
		"focusedKind==worktree": "focusedKind==worktree && page!=worktrees && page!=repos",
		"focusedKind==mine":     "focusedKind==mine",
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
