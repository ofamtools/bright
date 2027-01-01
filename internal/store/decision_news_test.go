package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// What was open before an update is not new, and what comes in after it is.
func TestOldDecisionsAreNotNewAfterAnUpdate(t *testing.T) {
	t.Parallel()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	noun := decisionNoun()
	if _, err := st.Create(t.Context(), "noun", "decision", map[string]any{"title": noun.Plural, "properties": noun.Properties}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"before", "after"} {
		made, err := st.Create(t.Context(), "decision", id, map[string]any{"title": "Which?", "status": "open", "direction": "from_agent"})
		if err != nil {
			t.Fatal(err)
		}
		if err := SeedDefaults(t.Context(), st); err != nil {
			t.Fatal(err)
		}
		if rec, err := st.Get(t.Context(), made.Ref()); err != nil || domain.IsNewDecision(rec) != (id == "after") {
			t.Errorf("%s: %v, %v", id, rec.Props, err)
		}
	}
}
