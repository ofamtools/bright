package keymap

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestFilterBarTraitRoutesSlashInFilterFieldModal(t *testing.T) {
	res := NewResolver(catalog.NewDefault(), nil)

	modalFacts := domain.Facts{
		Page:        "nouns",
		MajorMode:   "picker",
		OverlayOpen: true,
		OverlayKind: "picker",
		MinorModes:  []string{"minor.trait.filter_bar"},
		Extra:       map[string]string{"filterField": "true"},
	}
	m := res.Feed("/", modalFacts)
	if !m.Matched || m.Binding.Mode != "minor.trait.filter_bar" || m.Binding.Action != "ui.page.command" || m.Binding.Args["command"] != "filter" {
		t.Fatalf("expected / in glyphs modal to resolve via minor.trait.filter_bar, got %+v", m)
	}

	// While editing (insert mode), `/` must NOT intercept typing.
	insertFacts := modalFacts
	insertFacts.MajorMode = "insert"
	if m2 := res.Feed("/", insertFacts); m2.Matched && m2.Binding.Mode == "minor.trait.filter_bar" {
		t.Fatalf("minor.trait.filter_bar must not hijack / in insert mode: %+v", m2)
	}

	// Unrelated modal without filterField must not match minor.trait.filter_bar.
	otherModal := domain.Facts{
		Page:        "nouns",
		MajorMode:   "picker",
		OverlayOpen: true,
		OverlayKind: "help",
		MinorModes:  []string{"minor.trait.filter_bar"},
	}
	if m3 := res.Feed("/", otherModal); m3.Matched {
		t.Fatalf("minor.trait.filter_bar leaked into unrelated modal: %+v", m3)
	}
}
