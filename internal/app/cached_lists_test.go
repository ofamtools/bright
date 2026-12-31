package app

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/domain"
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

// Nouns with many records are read when a page asks, then kept, and follow the filters all the same.
func TestLargeNounsAreReadOnDemand(t *testing.T) {
	kinds := []string{"document", domain.CodeFileKind, "summary_report"}
	u := newSideTabsUI(t, 160, 40)
	c, ctx := u.a.ui.lists(), t.Context()
	u.a.refreshCacheIfNeeded()
	for _, kind := range kinds {
		if slices.Contains(windowKeys, cache.CacheKey(kind)) {
			t.Errorf("%s is read at the start", kind)
		}
		if _, err := u.st.Create(ctx, kind, "large-1", map[string]any{"title": "Red", "tags": []string{"red"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := u.st.Create(ctx, kind, "large-2", map[string]any{"title": "Plain"}); err != nil {
			t.Fatal(err)
		}
	}
	u.a.refreshCacheIfNeeded()
	has := func(kind, id string) bool {
		list, _ := c.pageList(kind, false)
		return slices.ContainsFunc(list, func(r domain.Record) bool { return r.ID == id })
	}
	for _, kind := range kinds {
		if !has(kind, "large-1") || !has(kind, "large-2") {
			t.Errorf("%s: a page that asks does not get them", kind)
		}
		if _, kept := c.lists.Get(cache.CacheKey(kind), nil); !kept {
			t.Errorf("%s is read again with every frame", kind)
		}
	}
	u.a.ui.activeTagFilter = "red"
	c.invalidateEpoch()
	u.a.refreshCacheIfNeeded()
	for _, kind := range []string{"document", domain.CodeFileKind} {
		if !has(kind, "large-1") || has(kind, "large-2") {
			t.Errorf("%s does not follow the tag filter", kind)
		}
	}
}
