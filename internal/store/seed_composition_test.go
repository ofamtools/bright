package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedNounCompositionFreshAndUpgrade(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// Ensure defaultNouns has no duplicate kinds.
	seen := map[string]bool{}
	for _, n := range defaultNouns() {
		if seen[n.Kind] {
			t.Errorf("duplicate noun kind %q in defaultNouns()", n.Kind)
		}
		seen[n.Kind] = true
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	attRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "attachment"})
	if err != nil {
		t.Fatalf("get noun:attachment: %v", err)
	}
	if want := []string{"file", "image", "clipboard"}; !slices.Equal(attRec.NounSchema().Also, want) {
		t.Fatalf("noun:attachment also = %v, want %v", attRec.NounSchema().Also, want)
	}

	imgRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "image"})
	if err != nil {
		t.Fatalf("get noun:image: %v", err)
	}
	if want := []string{"file"}; !slices.Equal(imgRec.NounSchema().Also, want) {
		t.Fatalf("noun:image also = %v, want %v", imgRec.NounSchema().Also, want)
	}

	if _, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "clipboard"}); err != nil {
		t.Fatalf("get noun:clipboard: %v", err)
	}
	for _, modeID := range []string{"minor.attachment", "minor.file", "minor.image", "minor.clipboard"} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: modeID}); err != nil {
			t.Fatalf("missing mode %q: %v", modeID, err)
		}
	}

	// Simulate an older DB where attachment had no `also` and spec.file.open_os still had `focusedKind==file`.
	if _, err := st.SetProperty(ctx, attRec.Ref(), "also", nil); err != nil {
		t.Fatalf("unset also: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "spec.file.open_os"}, "when", "focusedKind==file"); err != nil {
		t.Fatalf("set legacy when: %v", err)
	}
	if err := seedNounComposition(ctx, st); err != nil {
		t.Fatalf("seedNounComposition upgrade: %v", err)
	}
	upgradedAtt, err := st.Get(ctx, attRec.Ref())
	if err != nil {
		t.Fatalf("re-read noun:attachment: %v", err)
	}
	if want := []string{"file", "image", "clipboard"}; !slices.Equal(upgradedAtt.NounSchema().Also, want) {
		t.Fatalf("upgraded attachment also = %v, want %v", upgradedAtt.NounSchema().Also, want)
	}
	upgradedBind, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.file.open_os"})
	if err != nil {
		t.Fatalf("re-read spec.file.open_os: %v", err)
	}
	if got := upgradedBind.StringProp("when"); got != "" {
		t.Fatalf("upgraded spec.file.open_os when = %q, want empty", got)
	}

	// An emptied `also` is the owner's choice and stays empty at the next start.
	if _, err := st.SetProperty(ctx, attRec.Ref(), "also", []string{}); err != nil {
		t.Fatalf("empty also: %v", err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults after emptying also: %v", err)
	}
	emptied, err := st.Get(ctx, attRec.Ref())
	if err != nil {
		t.Fatalf("re-read noun:attachment: %v", err)
	}
	if got := emptied.NounSchema().Also; len(got) != 0 {
		t.Fatalf("emptied attachment also = %v, want it to stay empty", got)
	}
}
