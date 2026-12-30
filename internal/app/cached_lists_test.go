package app

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
)

func TestLazyNounCacheCreatesOnDemandAndNeverPanics(t *testing.T) {
	// Comment must NOT be eagerly preloaded into windowKeys at startup.
	if slices.Contains(windowKeys, cache.CacheKey("comment")) {
		t.Fatal("comment should be lazily cached on demand, not eagerly preloaded in windowKeys")
	}

	u := newSideTabsUI(t, 160, 40)
	c := u.a.ui.lists()

	// Before any page asks for comments, no cache entry should exist for it.
	if _, ok := c.lists.Get(cache.CacheKey("comment"), nil); ok {
		t.Fatal("comment cache entry must not exist before a page requests comments")
	}

	// Requesting any non-eager or unknown noun lazily creates the cache without panicking.
	for _, kind := range append(slices.Clone(sections.CachedExtraKinds), "custom_extension_noun") {
		recs, ok := c.pageList(kind, false)
		if !ok {
			t.Fatalf("pageList(%q) returned ok=false", kind)
		}
		if kind == "custom_extension_noun" && len(recs) != 0 {
			t.Fatalf("expected 0 records for unknown noun, got %d", len(recs))
		}
	}

	// Adding a comment invalidates the lazy cache on refresh and surfaces it on next read.
	if _, err := u.st.Create(context.Background(), "comment", "cmt-1", map[string]any{"body": "hello"}); err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	recs, ok := c.pageList("comment", false)
	if !ok || len(recs) != 1 || recs[0].ID != "cmt-1" {
		t.Fatalf("expected lazy comment cache to refresh with cmt-1, got ok=%v recs=%+v", ok, recs)
	}
}
