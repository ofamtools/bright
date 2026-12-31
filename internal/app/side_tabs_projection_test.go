package app

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

func TestSideProjectionReusesPlanAndDropsObsoleteGeometry(t *testing.T) {
	var p sideProjection
	key := sideStamp{snapshot: new(store.Snapshot), width: 26, height: 40, open: true}
	var pending chan<- sideFrame
	started := 0
	request := func() int {
		f := p.request(key, page.SideNav{}, time.Time{}, func(ch chan<- sideFrame) {
			started++
			pending = ch
		})
		return f.fixed
	}
	request()
	request()
	key.width++
	request()
	if started != 1 {
		t.Fatalf("overlapping requests: %d", started)
	}
	pending <- sideFrame{fixed: 1}
	if request() != 0 || started != 2 {
		t.Fatal("resize accepted old geometry")
	}
	pending <- sideFrame{fixed: 2}
	if request() != 2 || request() != 2 || started != 2 {
		t.Fatal("repeated projection for identical layout")
	}
	key.open = false
	if request() != 0 || started != 3 {
		t.Fatal("collapse accepted expanded rows")
	}
	pending <- sideFrame{fixed: 3}
	request()
	key.snapshot = new(store.Snapshot)
	if request() != 3 || started != 4 {
		t.Fatal("did not refresh after publication while keeping old data visible")
	}
}
