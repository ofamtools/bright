package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoTreeRefreshCoalescesWritesAndKeepsLastSnapshot(t *testing.T) {
	var cache dataCache
	var pending chan<- *domain.UndoTreeSnapshot
	starts := 0
	request := func(epoch int64, want string, loads int) {
		t.Helper()
		tree := cache.cachedUndoTree(epoch, func(result chan<- *domain.UndoTreeSnapshot) {
			starts++
			pending = result
		})
		if tree.CurrentID != want || starts != loads {
			t.Fatalf("epoch %d showed %q after %d loads, want %q after %d", epoch, tree.CurrentID, starts, want, loads)
		}
	}
	request(0, "", 1)
	request(1, "", 1)
	pending <- &domain.UndoTreeSnapshot{CurrentID: "first"}
	request(2, "first", 2)
	request(2, "first", 2)
	pending <- nil
	request(2, "first", 2)
	request(3, "first", 3)
	pending <- &domain.UndoTreeSnapshot{}
	request(3, "", 3)
	request(3, "", 3)
}
