package app

import (
	"testing"

	"bright/internal/catalog"
	"bright/internal/store"
)

// Every list that a page can ask for is in memory after a load, and none can be dropped.
func TestEveryListOfAWindowIsLoadedAndStays(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := New(Options{Store: st, Catalog: catalog.NewDefault()})
	a.refreshCacheIfNeeded()
	a.ui.cache.lists.Evict(0)
	for _, key := range listKeys() {
		if _, ok := a.ui.cache.lists.Get(key, nil); !ok {
			t.Errorf("the list %s is gone", key)
		}
	}
	for _, l := range cachedLists {
		a.cachedRecords(l.kind)
	}
	for _, kind := range unfilteredKinds {
		a.cachedRecords(kind)
	}
	defer func() {
		if recover() == nil {
			t.Error("a noun without a list gave an empty one")
		}
	}()
	a.cachedRecords("no_such_noun")
}
