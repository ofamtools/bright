package queue

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSerialQueueLimitsEnforceMaxReadyMaxBatchAndMaxRetries(t *testing.T) {
	l := newLaundry(t, map[string]any{
		"maxReady": 1, "maxBatch": 1, "maxRetries": 1, "clashLimit": 1,
	})
	ctx := context.Background()

	// 1. maxReady = 1 starts only one ready-pipeline run at a time even with 3 entries queued.
	for _, b := range []string{"a", "b", "c"} {
		l.add(b, b+"1")
	}
	l.look(time.Second)
	l.began("Wash")
	l.look(time.Second)
	l.starts("Wash")

	// 2. maxBatch = 1: when multiple entries are ready, Take returns strictly 1 branch (oldest first).
	entries, err := entriesOf(ctx, l.st, "basket", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, err := l.st.Patch(ctx, e.Ref(), map[string]any{
			"state": domain.EntryReady, "readyAt": stamp(l.now), "readyCommit": e.StringProp("commit"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	run, err := l.st.Create(ctx, "run", "run-serial-1", map[string]any{"pipelineId": "Dry", "status": "running"})
	if err != nil {
		t.Fatal(err)
	}
	taken, err := Take(ctx, l.st, "basket", run.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(taken.EntryIDs) != 1 || taken.Branches[0] != "a" {
		t.Fatalf("Take with maxBatch=1 returned %v (%v), want 1 oldest branch [a]", taken.EntryIDs, taken.Branches)
	}

	// 3. maxRetries = 1: 1st PutBack increments timesAgain to 1; 2nd PutBack immediately moves to waits_for_you.
	eID := taken.EntryIDs[0]
	if err := PutBack(ctx, l.st, eID, "first failure"); err != nil {
		t.Fatal(err)
	}
	rec, _ := l.st.Get(ctx, domain.Ref{Kind: kind, ID: eID})
	if rec.StringProp("state") != domain.EntryGettingReady || rec.IntProp("timesAgain") != 1 {
		t.Fatalf("after 1st PutBack: state=%q timesAgain=%d, want getting_ready/1", rec.StringProp("state"), rec.IntProp("timesAgain"))
	}
	if _, err := l.st.Patch(ctx, rec.Ref(), map[string]any{"state": domain.EntryTaken}); err != nil {
		t.Fatal(err)
	}
	if err := PutBack(ctx, l.st, eID, "second failure"); err != nil {
		t.Fatal(err)
	}
	rec, _ = l.st.Get(ctx, domain.Ref{Kind: kind, ID: eID})
	if rec.StringProp("state") != domain.EntryWaitsForYou {
		t.Fatalf("after 2nd PutBack with maxRetries=1: state=%q, want waits_for_you", rec.StringProp("state"))
	}

	// 4. clashLimit = 1: 2nd batch clash immediately moves to waits_for_you instead of waiting for 8.
	e2 := entries[1]
	if _, err := l.st.Patch(ctx, e2.Ref(), map[string]any{"state": domain.EntryTaken}); err != nil {
		t.Fatal(err)
	}
	if err := PutBack(ctx, l.st, e2.ID, "clashes with main"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.st.Patch(ctx, e2.Ref(), map[string]any{"state": domain.EntryTaken}); err != nil {
		t.Fatal(err)
	}
	if err := PutBack(ctx, l.st, e2.ID, "clashes with main again"); err != nil {
		t.Fatal(err)
	}
	rec2, _ := l.st.Get(ctx, e2.Ref())
	if rec2.StringProp("state") != domain.EntryWaitsForYou {
		t.Fatalf("after 2nd clash with clashLimit=1: state=%q, want waits_for_you", rec2.StringProp("state"))
	}
}
