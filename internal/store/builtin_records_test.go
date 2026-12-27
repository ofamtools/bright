package store

import (
	"errors"
	"testing"

	"bright/internal/domain"
)

// The records of all files are made, and one that the owner deletes does not come back.
func TestRecordsInFilesAreMadeOnce(t *testing.T) {
	ctx, st := seededStore(t)
	for _, ref := range []domain.Ref{{Kind: "form_field", ID: "markdown"}, {Kind: "connector", ID: "slack"}} {
		if err := st.Delete(ctx, ref); err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get(ctx, ref); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s came back: %v", ref, err)
		}
	}
}
