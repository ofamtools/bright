package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOlderDatabaseStopsShowingPanesAsDotsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pane := domain.Ref{Kind: "noun", ID: "pane"}
	for had, want := range map[string]string{domain.DotBarLive: domain.DotBarNever, domain.DotBarAlways: domain.DotBarAlways} {
		st, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if _, err := st.Create(ctx, "noun", "pane", map[string]any{"title": "Pane", domain.ShowInDotBarProp: had}); err != nil {
			t.Fatal(err)
		}
		seeded := func(want string) {
			t.Helper()
			if err := SeedDefaults(ctx, st); err != nil {
				t.Fatal(err)
			}
			rec, err := st.Get(ctx, pane)
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.StringProp(domain.ShowInDotBarProp); got != want {
				t.Errorf("a pane that was %q is %q, want %q", had, got, want)
			}
		}
		seeded(want)
		// What the owner chooses after that stays.
		if _, err := st.SetProperty(ctx, pane, domain.ShowInDotBarProp, domain.DotBarLive); err != nil {
			t.Fatal(err)
		}
		seeded(domain.DotBarLive)
	}
}

func TestPaneAndTurnHomesMigrateOnlyFeedOnce(t *testing.T) {
	ctx := context.Background()
	for _, migrated := range []string{"pane", "turn"} {
		t.Run(migrated, func(t *testing.T) {
			st, err := Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			homes := map[string]string{"pane": domain.HomeShow, "turn": domain.HomeShow}
			homes[migrated] = "feed"
			for kind, home := range homes {
				if _, err := st.Create(ctx, "noun", kind, map[string]any{domain.OpensOnProp: home}); err != nil {
					t.Fatal(err)
				}
			}
			seedAndCheck := func(want string) {
				t.Helper()
				if err := seedNounHomes(ctx, st); err != nil {
					t.Fatal(err)
				}
				homes[migrated] = want
				for kind, expected := range homes {
					rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
					if err != nil {
						t.Fatal(err)
					}
					if got := rec.StringProp(domain.OpensOnProp); got != expected {
						t.Fatalf("%s opens on %q, want %q", kind, got, expected)
					}
				}
			}
			seedAndCheck("by_pane")
			if _, err := st.SetProperty(ctx, domain.Ref{Kind: "noun", ID: migrated}, domain.OpensOnProp, "feed"); err != nil {
				t.Fatal(err)
			}
			seedAndCheck("feed")
		})
	}
}
