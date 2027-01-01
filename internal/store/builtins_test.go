package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// What Default says without a database is what a new database gets.
func TestDefaultsAreWhatANewDatabaseGets(t *testing.T) {
	all, err := Builtins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for kind, items := range map[string][]domain.Builtin{"binding": all.Keys, "setting": all.Settings} {
		for _, want := range items {
			got, ok := Default(domain.Ref{Kind: kind, ID: want.ID})
			if !ok || got.Key != want.Key || got.Mode != want.Mode || got.When != want.When || !domain.SameValue(got.Value, want.Value) {
				t.Errorf("%s %s: %+v, a new database has %+v", kind, want.ID, got, want)
			}
		}
	}
}

// A database that has the user's own g I row already keeps that one, and existing settings
// learn what their value is without losing it.
func TestSeedingAgainKeepsRowsAndDescribesValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	topics := map[string]any{"key": "g I", "mode": "normal", "action": "ui.page.topics", "label": "topics", "when": "", "priority": 10, "enabled": true, "builtin": true}
	if _, err := s.Upsert(ctx, "binding", "bind.page.topics", topics); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upsert(ctx, "setting", "ui.pinned_pages", map[string]any{"value": "topics,by_pane", "valueType": "string"}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, s); err != nil {
		t.Fatal(err)
	}
	recs, err := s.List(ctx, domain.Query{Kind: "binding", Filters: map[string]string{"action": "ui.page.topics"}})
	if err != nil || len(recs) != 1 || recs[0].StringProp("key") != "g I" {
		t.Fatalf("one row opens Topics with g I: %v %v", recs, err)
	}
	pins, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.pinned_pages"})
	if err != nil || pins.StringProp("listOf") != "page" || pins.StringProp("value") != "topics,by_pane" {
		t.Fatalf("the pins are described and kept: %+v %v", pins.Props, err)
	}
}

// The states that the code writes are the ones that the data of the noun offers.
func TestTheRecordsInFilesComeWithANewDatabase(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := SeedDefaults(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if on, err := s.Get(t.Context(), domain.Ref{Kind: "setting", ID: domain.TrustWorktreesSetting}); err != nil || !on.BoolProp("value") {
		t.Errorf("the setting: %v %v", on.Props, err)
	}
	noun, err := s.Get(t.Context(), domain.Ref{Kind: "noun", ID: domain.TrustedFolderKind})
	if err != nil {
		t.Fatal(err)
	}
	for prop, want := range map[string][]string{
		"state":  {domain.TrustAdding, domain.TrustAdded, domain.TrustNotAdded, domain.TrustStuck, domain.TrustTakenOff},
		"before": {domain.TrustNoEntry, domain.TrustNoAnswer, domain.TrustNotYet},
	} {
		if spec, _ := noun.NounSchema().PropertySpec(prop); !slices.Equal(spec.Options, want) {
			t.Errorf("%s offers %v, want %v", prop, spec.Options, want)
		}
	}
}
