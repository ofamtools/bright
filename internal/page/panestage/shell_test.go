package panestage_test

import (
	"testing"

	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/panestage"
)

func TestSyncAfterPaneRemoval(t *testing.T) {
	s := panestage.New()
	rail := panenav.List{Items: []panenav.Item{
		{Key: "first", PaneID: "a"}, {Key: "second", PaneID: "b"},
		{Key: "third", PaneID: "c"}, {Key: "fourth", PaneID: "d"},
	}}
	s.SelectIndex(2, rail)
	rail.Items = []panenav.Item{rail.Items[0], rail.Items[1], rail.Items[3]}
	if got := s.Sync(rail); got != 2 || s.PaneID() != "d" {
		t.Fatalf("successor = %d %s", got, s.PaneID())
	}
	rail.Items = rail.Items[:2]
	if got := s.Sync(rail); got != 1 || s.PaneID() != "b" {
		t.Fatalf("last = %d %s", got, s.PaneID())
	}
}
