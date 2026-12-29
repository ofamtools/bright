package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestInsertFilterModeMigratesLegacyOverlayOpenGuard(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ref := domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.insert"}
	for saved, want := range map[string]string{
		"overlayOpen":              "filterByMode",
		"overlayOpen || filtering": "filterByMode",
		"page==config":             "page==config",
	} {
		if _, err := s.Upsert(t.Context(), ref.Kind, ref.ID, map[string]any{
			"key": "ctrl+r", "mode": "insert", "action": "ui.filter_mode.cycle", "builtin": true, "when": saved,
		}); err != nil {
			t.Fatal(err)
		}
		if err := offerFilterModeWhereItWorks(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		if rec, err := s.Get(t.Context(), ref); err != nil || rec.StringProp("when") != want {
			t.Errorf("%q became %q (%v), want %q", saved, rec.StringProp("when"), err, want)
		}
	}
}

func TestPaneAttachMigratesToRespectFocusedDot(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ref := domain.Ref{Kind: "binding", ID: "spec.pane.attach"}
	for saved, want := range map[string]string{
		"focusedKind==pane":          "focusedKind==pane && !dotFocused",
		"focusedKind==pane && !busy": "focusedKind==pane && !busy",
	} {
		if _, err := s.Upsert(t.Context(), ref.Kind, ref.ID, map[string]any{
			"key": "enter", "mode": "minor.pane", "action": "pane.attach", "builtin": true, "when": saved,
		}); err != nil {
			t.Fatal(err)
		}
		if err := respectFocusedDotOnPaneAttach(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		if rec, err := s.Get(t.Context(), ref); err != nil || rec.StringProp("when") != want {
			t.Errorf("%q became %q (%v), want %q", saved, rec.StringProp("when"), err, want)
		}
	}
}

func TestMissingNounMinorModesSeeded(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := SeedDefaults(t.Context(), s); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"minor.attachment", "minor.cli_action", "minor.extension", "minor.verb"} {
		if _, err := s.Get(t.Context(), domain.Ref{Kind: "mode", ID: id}); err != nil {
			t.Errorf("expected seeded mode %q: %v", id, err)
		}
	}
}
