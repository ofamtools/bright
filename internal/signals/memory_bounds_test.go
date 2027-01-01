package signals

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

func TestMemoryBoundsSeenCap(t *testing.T) {
	t.Run("seen_set_bounds_10000_unique_keys", func(t *testing.T) {
		const capLimit = 256
		s := newSeenSet()
		for i := range 10000 {
			s.add(fmt.Sprintf("sig-%05d", i), capLimit)
			if got := s.len(); got > capLimit {
				t.Fatalf("after %d inserts seenSet.len() = %d, exceeds cap %d", i+1, got, capLimit)
			}
		}
		if got := s.len(); got != capLimit {
			t.Fatalf("final seenSet.len() = %d, want %d", got, capLimit)
		}
		// Oldest key was evicted; newest key is retained.
		if s.has("sig-00000") {
			t.Fatal("expected oldest key sig-00000 to be evicted")
		}
		if !s.has("sig-09999") {
			t.Fatal("expected newest key sig-09999 to be retained")
		}
		if len(s.order) > capLimit*2 {
			t.Fatalf("seenSet.order length = %d, expected bounded compaction <= %d", len(s.order), capLimit*2)
		}
	})

	t.Run("extractor_honors_setting_seen_max_entries", func(t *testing.T) {
		ctx := context.Background()
		st, err := store.Open(filepath.Join(t.TempDir(), "signals.db"))
		if err != nil {
			t.Fatalf("store.Open: %v", err)
		}
		defer st.Close()
		if _, err := st.Upsert(ctx, "setting", SettingSeenMaxEntries, map[string]any{"value": 64}); err != nil {
			t.Fatalf("upsert %s: %v", SettingSeenMaxEntries, err)
		}

		ex := NewExtractor(st)
		for i := range 120 {
			text := fmt.Sprintf("See https://example.com/item/%04d for details.", i)
			ex.ScanDetailed(ctx, "pane-1", "", text)
		}
		if got := ex.SeenCount(); got > 64 {
			t.Fatalf("Extractor.SeenCount() = %d, want <= 64", got)
		}
	})
}

func TestMemoryBoundsPrunePanes(t *testing.T) {
	ex := NewExtractor(nil)
	settler := NewSettler(ex)
	defer settler.Stop()

	now := time.Now()
	for i := range 200 {
		paneID := fmt.Sprintf("pane-%03d", i)
		ex.mu.Lock()
		ex.recent[paneID+"\x00link"] = []recentCapture{{Kind: "link", ID: "lnk-1", Value: "https://example.com", UpdatedAt: now}}
		ex.lastHook[paneID] = now
		ex.mu.Unlock()
		ex.hookPanes.lock(paneID)()
		ex.turnWrites.lock(paneID)()

		settler.Due(paneID, "running")
		settler.mu.Lock()
		settler.settled[paneID] = now
		settler.mu.Unlock()
	}

	live := map[string]struct{}{
		"pane-000": {},
		"pane-001": {},
	}
	ex.PrunePanes(live, time.Hour)
	if !ex.HasRecentHook("pane-150", time.Hour) {
		t.Fatal("PrunePanes dropped a hook that still holds its status against the screen")
	}
	ex.PrunePanes(live, 0)
	settler.PrunePanes(live)

	ex.mu.Lock()
	recentLen := len(ex.recent)
	lastHookLen := len(ex.lastHook)
	ex.mu.Unlock()
	if recentLen != 2 {
		t.Fatalf("Extractor.recent len after prune = %d, want 2", recentLen)
	}
	if lastHookLen != 2 {
		t.Fatalf("Extractor.lastHook len after prune = %d, want 2", lastHookLen)
	}
	if got := ex.hookPanes.count(); got != 2 {
		t.Fatalf("Extractor.hookPanes len after prune = %d, want 2", got)
	}
	if got := ex.turnWrites.count(); got != 2 {
		t.Fatalf("Extractor.turnWrites len after prune = %d, want 2", got)
	}

	settler.mu.Lock()
	sightsLen := len(settler.sights)
	settledLen := len(settler.settled)
	settler.mu.Unlock()
	if sightsLen != 2 {
		t.Fatalf("Settler.sights len after prune = %d, want 2", sightsLen)
	}
	if settledLen != 2 {
		t.Fatalf("Settler.settled len after prune = %d, want 2", settledLen)
	}
}
