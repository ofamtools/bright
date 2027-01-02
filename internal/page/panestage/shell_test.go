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

func TestSyncPrefersWorkingAndLiveOverClosed(t *testing.T) {
	rail := panenav.List{Items: []panenav.Item{
		{Key: "closed:old", PaneID: "old", Section: panenav.SecClosed, State: panenav.StateClosed},
		{Key: "panes:idle", PaneID: "idle", Section: panenav.SecPanes, State: panenav.StateIdle},
		{Key: "working:live", PaneID: "live", Section: panenav.SecWorking, State: panenav.StateWorking},
	}}

	// Initial selection prefers the working pane over closed or idle panes.
	s := panestage.New()
	if got := s.Sync(rail); got != 2 || s.PaneID() != "live" {
		t.Fatalf("initial Sync = idx %d pane %q, want idx 2 pane live", got, s.PaneID())
	}

	// If the currently focused live pane moves to CLOSED while another live pane exists,
	// Sync jumps to a live pane instead of stranding the user on CLOSED.
	afterClose := panenav.List{Items: []panenav.Item{
		{Key: "panes:idle", PaneID: "idle", Section: panenav.SecPanes, State: panenav.StateIdle},
		{Key: "closed:live", PaneID: "live", Section: panenav.SecClosed, State: panenav.StateClosed},
	}}
	if got := s.Sync(afterClose); got != 0 || s.PaneID() != "idle" {
		t.Fatalf("after close Sync = idx %d pane %q, want idx 0 pane idle", got, s.PaneID())
	}

	// Explicitly selecting a CLOSED row stays on that closed row.
	s.SelectIndex(1, afterClose)
	if got := s.Sync(afterClose); got != 1 || s.PaneID() != "live" {
		t.Fatalf("explicit closed selection Sync = idx %d pane %q, want idx 1 pane live", got, s.PaneID())
	}
}
