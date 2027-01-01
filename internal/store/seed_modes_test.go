package store

import (
	"maps"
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

func TestPaneAttachMigratesToVisibleTerminals(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ref := domain.Ref{Kind: "binding", ID: "spec.pane.attach"}
	for saved, want := range map[string]string{
		"focusedKind==pane":                "termVisible && !dotFocused",
		"!dotFocused":                      "termVisible && !dotFocused",
		"focusedKind==pane && !dotFocused": "termVisible && !dotFocused",
		"focusedKind==pane && !busy":       "focusedKind==pane && !busy",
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

func TestSavedKeysLoseTheGuardThatTheirModeAlreadyIs(t *testing.T) {
	t.Parallel()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := SeedDefaults(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id, saved, want string
		props           map[string]any
	}{
		{id: "spec.pane.attach", saved: "focusedKind==pane && !dotFocused", want: "termVisible && !dotFocused"},
		{id: "spec.task.fold", saved: "focusedKind==task", want: ""},
		{id: "bind.tasks.hub_lanes", saved: "page==tasks", want: ""},
		{id: "bind.tasks.list_back_now", saved: "page==tasks && tasksList==one", want: "tasksList==one", props: map[string]any{"key": "f9"}},
		{id: "spec.task.indent", saved: "focusedKind==task && !busy", want: "focusedKind==task && !busy"},
		{id: "spec.task.outdent", saved: "focusedKind==task", want: "focusedKind==task", props: map[string]any{"mode": "normal"}},
		{id: "spec.task.cycle_status", saved: "focusedKind==task", want: "focusedKind==task", props: map[string]any{"builtin": false}},
	}
	for _, c := range cases {
		patch := map[string]any{"when": c.saved}
		maps.Copy(patch, c.props)
		if _, err := s.Patch(t.Context(), domain.Ref{Kind: "binding", ID: c.id}, patch); err != nil {
			t.Fatal(err)
		}
	}
	if err := SeedDefaults(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		rec, err := s.Get(t.Context(), domain.Ref{Kind: "binding", ID: c.id})
		if err != nil || rec.StringProp("when") != c.want {
			t.Errorf("%s: %q became %q (%v), want %q", c.id, c.saved, rec.StringProp("when"), err, c.want)
		}
		for name, want := range c.props {
			if got := rec.Props[name]; got != want {
				t.Errorf("%s: %s became %v, want %v", c.id, name, got, want)
			}
		}
	}
}
