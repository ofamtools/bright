package turns

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestForReturnsCanonicalOwnerPerStore(t *testing.T) {
	st1 := openTestStore(t)
	st2 := openTestStore(t)

	if For(st1) != For(st1) {
		t.Fatal("For(st1) must return the same canonical Turns owner")
	}
	if For(st1) == For(st2) {
		t.Fatal("distinct stores must receive distinct Turns owners")
	}
	if unlock := For(nil).LockPane(""); unlock == nil {
		t.Fatal("LockPane on empty pane must return a non-nil unlock")
	} else {
		unlock()
	}
}

func TestTurnsConcurrentWritersSerializePerPane(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	owner := For(st)

	const paneID = "pane-race"
	initial, err := owner.Begin(ctx, BeginInput{
		PaneID:  paneID,
		TaskID:  "task-1",
		Harness: "claude",
		Role:    "user",
		Status:  "working",
		Prompt:  "initial prompt",
		Unread:  true,
	})
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	var activeWriters atomic.Int32
	var maxConcurrent atomic.Int32
	trackLock := func() func() {
		unlock := owner.LockPane(paneID)
		cur := activeWriters.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		return func() {
			activeWriters.Add(-1)
			unlock()
		}
	}

	var wg sync.WaitGroup
	// 1. Hook writer: patches hook response + hookEvent concurrently.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 20 {
			_, err := owner.Patch(ctx, initial, map[string]any{
				"hookEvent": fmt.Sprintf("stop-%d", i),
				"response":  fmt.Sprintf("hook answer %d", i),
			})
			if err != nil {
				t.Errorf("hook Patch %d: %v", i, err)
			}
		}
	}()

	// 2. Daemon screen settler: settles and updates status concurrently.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 20 {
			_, err := owner.Settle(ctx, paneID, func(newest map[string]domain.Record) (domain.Record, map[string]any, bool) {
				tr, ok := newest[paneID]
				if !ok {
					return domain.Record{}, nil, false
				}
				patch := map[string]any{"status": "done", "captureSource": fmt.Sprintf("screen-%d", i)}
				PruneUnchanged(tr, patch)
				return tr, patch, len(patch) > 0
			})
			if err != nil {
				t.Errorf("daemon Settle %d: %v", i, err)
			}
		}
	}()

	// 3. Dispatch writer: sets summary & promptSummary concurrently, plus creates follow-up turns.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 10 {
			if _, err := owner.SetPropertyByID(ctx, initial.ID, paneID, "summary", fmt.Sprintf("summary-%d", i)); err != nil {
				t.Errorf("dispatch SetPropertyByID %d: %v", i, err)
			}
			if _, err := owner.SetProperty(ctx, initial, "promptSummary", fmt.Sprintf("prompt-sum-%d", i)); err != nil {
				t.Errorf("dispatch SetProperty %d: %v", i, err)
			}
			if i%3 == 0 {
				if _, err := owner.Begin(ctx, BeginInput{
					PaneID:  paneID,
					Harness: "claude",
					Role:    "user",
					Status:  "working",
					Prompt:  fmt.Sprintf("follow-up %d", i),
					Unread:  true,
				}); err != nil {
					t.Errorf("dispatch Begin %d: %v", i, err)
				}
			}
		}
	}()

	// 4. Direct LockPane verifier: proves mutual exclusion on paneID.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 20 {
			done := trackLock()
			time.Sleep(time.Millisecond)
			done()
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 20 {
			done := trackLock()
			time.Sleep(time.Millisecond)
			done()
		}
	}()

	wg.Wait()

	if got := maxConcurrent.Load(); got != 1 {
		t.Fatalf("expected strict per-pane mutual exclusion (maxConcurrent=1), got %d", got)
	}

	got, err := st.Get(ctx, initial.Ref())
	if err != nil {
		t.Fatalf("Get initial turn: %v", err)
	}
	for _, key := range []string{"hookEvent", "response", "summary", "promptSummary"} {
		if got.StringProp(key) == "" {
			t.Errorf("lost field %q after concurrent writes; props=%+v", key, got.Props)
		}
	}
}

func TestTurnsDifferentPanesDoNotBlockEachOther(t *testing.T) {
	st := openTestStore(t)
	owner := For(st)

	unlockA := owner.LockPane("pane-a")
	defer unlockA()

	acquiredB := make(chan struct{})
	go func() {
		unlockB := owner.LockPane("pane-b")
		close(acquiredB)
		unlockB()
	}()

	select {
	case <-acquiredB:
	case <-time.After(2 * time.Second):
		t.Fatal("locking pane-b blocked while pane-a was held")
	}
}

func TestTurnsSettleAndPruneUnchanged(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	owner := For(st)

	oldTurn, err := owner.Begin(ctx, BeginInput{
		PaneID: "pane-settle", Harness: "claude", Role: "user", Status: "working", Prompt: "first",
	})
	if err != nil {
		t.Fatalf("Begin old: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	newTurn, err := owner.Begin(ctx, BeginInput{
		PaneID: "pane-settle", Harness: "claude", Role: "user", Status: "working", Prompt: "second",
	})
	if err != nil {
		t.Fatalf("Begin new: %v", err)
	}

	updated, err := owner.Settle(ctx, "pane-settle", func(newest map[string]domain.Record) (domain.Record, map[string]any, bool) {
		tr := newest["pane-settle"]
		patch := map[string]any{"status": "done", "prompt": "second"}
		PruneUnchanged(tr, patch)
		if _, keptPrompt := patch["prompt"]; keptPrompt {
			t.Errorf("PruneUnchanged should have dropped unchanged prompt key")
		}
		return tr, patch, len(patch) > 0
	})
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if updated.ID != newTurn.ID || updated.StringProp("status") != "done" {
		t.Fatalf("unexpected settled newest turn: id=%q status=%q", updated.ID, updated.StringProp("status"))
	}
	gotOld, err := st.Get(ctx, oldTurn.Ref())
	if err != nil {
		t.Fatalf("Get oldTurn: %v", err)
	}
	if gotOld.StringProp("status") != "answered" {
		t.Fatalf("expected superseded turn marked answered, got %q", gotOld.StringProp("status"))
	}
}
