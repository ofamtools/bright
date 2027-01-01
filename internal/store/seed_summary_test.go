package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTheSummaryPromptOfATurnIsRenewedUnlessTheOwnerWroteIt(t *testing.T) {
	t.Parallel()
	ctx, st := seededStore(t)
	ref := domain.Ref{Kind: "prompt", ID: "prompt-summary-turn"}
	for before, want := range map[string]string{turnPromptTextOld: turnPromptText, "Mine: three words.": "Mine: three words."} {
		if _, err := st.SetProperty(ctx, ref, "body", before); err != nil {
			t.Fatal(err)
		}
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatal(err)
		}
		if rec, err := st.Get(ctx, ref); err != nil || rec.StringProp("body") != want {
			t.Errorf("%q became %q (%v)", before, rec.StringProp("body"), err)
		}
	}
}
