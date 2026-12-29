package archtest

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// TestCanonicalBindingKeyNames ensures every key token registered in the catalog
// and default bindings is parseable by keymap.ParseKey and matches its canonical
// decoded token (catching dead keys like "shift+tab" or unsupported function keys).
func TestCanonicalBindingKeyNames(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	for _, b := range res.AllBindings() {
		for _, tok := range strings.Fields(b.Key) {
			k, err := keymap.ParseKey(tok)
			if err != nil {
				t.Errorf("binding %s (%s) has unparseable key token %q: %v", b.ID, b.Action, tok, err)
				continue
			}
			if k.Name != tok {
				t.Errorf("binding %s (%s) uses non-canonical key token %q (canonical: %q)", b.ID, b.Action, tok, k.Name)
			}
		}
	}
}

// TestNoNewPrefixOcclusions prevents introducing new chord prefix collisions where
// a shorter binding is a strict token prefix of a longer binding in a co-occurring mode.
func TestNoNewPrefixOcclusions(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	report := keymap.AnalyzeGaps(res.AllBindings())

	// Pre-existing documented prefix occlusions awaiting explicit owner approval to move.
	known := map[string]bool{
		"g h -> g h a": true,
		"g h -> g h d": true,
		"g h -> g h l": true,
		"g h -> g h o": true,
		"g h -> g h p": true,
		"g h -> g h t": true,
	}
	for _, occ := range report.PrefixOcclusions {
		sig := occ.ShortKey + " -> " + occ.LongKey
		if !known[sig] {
			t.Errorf("NEW PREFIX OCCLUSION: %q (%s in %s) is occluded by %q (%s in %s)",
				occ.ShortKey, occ.ShortAction, occ.ShortMode, occ.LongKey, occ.LongAction, occ.LongMode)
		}
	}
}

// TestSeededNounMinorModesExist verifies that every MinorMode declared by a seeded
// NounSchema has a corresponding seeded `mode` record so it can activate at runtime.
func TestSeededNounMinorModesExist(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	nouns, err := st.List(ctx, domain.Query{Kind: "noun"})
	if err != nil {
		t.Fatalf("list nouns: %v", err)
	}
	modes, err := st.List(ctx, domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	modeSet := map[string]bool{}
	for _, m := range modes {
		modeSet[m.ID] = true
	}
	for _, n := range nouns {
		mm := strings.TrimSpace(n.StringProp("minorMode"))
		if mm != "" && !modeSet[mm] {
			t.Errorf("noun %q declares minorMode %q, which is not seeded as a mode record", n.ID, mm)
		}
	}
}
