package store

import (
	"errors"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// The records of all files are made, and one that the owner deletes does not come back.
func TestRecordsInFilesAreMadeOnce(t *testing.T) {
	t.Parallel()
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

// A schedule that comes with Mabuchii waits before its first run, and does not fire at the first start.
func TestSchedulesInFilesWaitBeforeTheirFirstRun(t *testing.T) {
	ctx, st := seededStore(t)
	rec, err := st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sched-connector-sync"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := time.Parse(time.RFC3339, rec.StringProp("nextRunAt"))
	if wait := time.Until(next); err != nil || wait < 4*time.Minute || wait > 5*time.Minute {
		t.Errorf("nextRunAt is %q: %v", rec.StringProp("nextRunAt"), err)
	}
}
