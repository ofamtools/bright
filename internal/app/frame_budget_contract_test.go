package app

import (
	"io"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

// TestSteadyFrameHostedFactsAndAllocsBounded is a deterministic performance guardrail
// asserting that per-frame hostedFacts() memoization keeps recomputations <= 2 per steady
// frame, composedKinds lookups allocate 0 times, CaptureIndicatorsInPlace allocates 0 times,
// and steady-frame allocation counts stay within headroom ceilings across major pages.
func TestSteadyFrameHostedFactsAndAllocsBounded(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDemo(ctx, st); err != nil {
		t.Fatal(err)
	}

	cat := catalog.NewDefault()
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Dispatcher: dispatch.New(st, cat, nil, nil),
	})
	a.SetSize(160, 48)
	a.refreshCacheIfNeeded()

	// Verify composedKinds is precomputed on schema reload (0 allocs on steady lookups).
	composedAllocs := testing.AllocsPerRun(20, func() {
		got := a.ui.composedKinds("task")
		if len(got) == 0 || got[0] != "task" {
			t.Fatalf("composedKinds(task) = %v", got)
		}
	})
	if composedAllocs != 0 {
		t.Fatalf("composedKinds(task) allocated %.0f times per call, want 0", composedAllocs)
	}

	// Verify per-frame hostedFacts memoization + invalidation semantics.
	a.ui.standOn(pageTasks)
	a.hosted.beginFrameFacts()
	_, ok := a.hostedFacts()
	if !ok {
		t.Fatal("expected hostedFacts for pageTasks")
	}
	_, _ = a.hostedFacts()
	_, _ = a.hostedFacts()
	if got := a.hosted.frameFactMisses(); got != 1 {
		t.Fatalf("repeated hostedFacts within frame missed %d times, want 1", got)
	}
	a.tellShown(page.Settle{W: 120, H: 40})
	_, _ = a.hostedFacts()
	if got := a.hosted.frameFactMisses(); got != 2 {
		t.Fatalf("hostedFacts after tellShown missed %d times, want 2", got)
	}
	a.ui.standOn(pageFeed)
	_, _ = a.hostedFacts()
	if got := a.hosted.frameFactMisses(); got != 3 {
		t.Fatalf("hostedFacts after page switch missed %d times, want 3", got)
	}
	a.hosted.endFrameFacts()

	// Verify CaptureIndicatorsInPlace allocates 0 times once warm, and fast-path skips lookups
	// when indicators help is disabled and no highlight is active.
	pal := render.DefaultPalette()
	scr := render.NewScreen(80, 20)
	scr.BeginFrame(pal.Bg)
	scr.DrawBadge(2, 2, 30, "[review]", pal.Bg, pal.Cyan, true)
	scr.DrawText(2, 4, 20, "running", pal.Emerald, pal.Bg, 0)
	scr.CaptureIndicatorsInPlace()
	if got := len(scr.CapturedIndicators()); got < 2 {
		t.Fatalf("expected >= 2 captured indicators when enabled, got %d", got)
	}
	captureAllocs := testing.AllocsPerRun(20, func() {
		scr.CaptureIndicatorsInPlace()
	})
	if captureAllocs != 0 {
		t.Fatalf("CaptureIndicatorsInPlace allocated %.0f times per run, want 0", captureAllocs)
	}
	scr.SetIndicatorsEnabled(false)
	scr.BeginFrame(pal.Bg)
	scr.DrawBadge(2, 2, 30, "[review]", pal.Bg, pal.Cyan, true)
	scr.DrawText(2, 4, 20, "running", pal.Emerald, pal.Bg, 0)
	if got := len(scr.SnapshotIndicators()); got != 0 {
		t.Fatalf("expected 0 recorded indicators when disabled with no highlight, got %d", got)
	}
	scr.SetHighlightIndicator("status:review")
	scr.BeginFrame(pal.Bg)
	scr.DrawBadge(2, 2, 30, "[review]", pal.Bg, pal.Cyan, true)
	if got := len(scr.SnapshotIndicators()); got == 0 {
		t.Fatal("expected indicators to record when highlight key is active even if help disabled")
	}

	// Deterministic steady-frame hostedFacts call-count & alloc ceilings across major pages
	// (~40-50% headroom over baseline so real regressions fail deterministically without flakes).
	pages := []struct {
		id         pageID
		maxAllocs  float64
		maxFactHit int
	}{
		{id: pageDashboard, maxAllocs: 26000, maxFactHit: 2},
		{id: pageTasks, maxAllocs: 26000, maxFactHit: 2},
		{id: pageFeed, maxAllocs: 20000, maxFactHit: 2},
		{id: pageAgents, maxAllocs: 12000, maxFactHit: 2},
		{id: pageData, maxAllocs: 185000, maxFactHit: 2},
	}
	for _, tc := range pages {
		t.Run(string(tc.id), func(t *testing.T) {
			a.refreshCacheIfNeeded()
			a.ui.standOn(tc.id)
			// Prime caches and steady-state buffers.
			for range 3 {
				a.renderFrame(io.Discard, nil)
			}
			a.renderFrame(io.Discard, nil)
			misses := a.hosted.frameFactMisses()
			if misses < 1 || misses > tc.maxFactHit {
				t.Fatalf("%s steady frame hostedFacts misses = %d, want 1..%d", tc.id, misses, tc.maxFactHit)
			}
			allocs := testing.AllocsPerRun(5, func() {
				a.renderFrame(io.Discard, nil)
			})
			t.Logf("%s: hostedFacts misses=%d, allocs/frame=%.0f (ceiling %.0f)", tc.id, misses, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Fatalf("%s steady frame allocs/run = %.0f, exceeds ceiling %.0f", tc.id, allocs, tc.maxAllocs)
			}
		})
	}
}
