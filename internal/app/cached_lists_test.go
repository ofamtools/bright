package app

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
)

func TestByPaneCachedExtraKindsHaveCachedLists(t *testing.T) {
	for _, kind := range sections.CachedExtraKinds {
		if !slices.Contains(unfilteredKinds, kind) && !slices.Contains(windowKeys, cache.CacheKey(kind)) {
			t.Errorf("bypane CachedExtraKinds noun %q is missing from cachedLists/unfilteredKinds", kind)
		}
	}
}
