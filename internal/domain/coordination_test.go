package domain

import (
	"testing"
	"time"
)

func TestAStuckAgentCannotKeepTheReleaseTurn(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		turn ReleaseTurn
		want bool
	}{
		{"free", ReleaseTurn{}, false},
		{"open pane", ReleaseTurn{PaneID: "p", PaneOpen: true, Since: now.Add(-time.Minute)}, false},
		{"open pane for too long", ReleaseTurn{PaneID: "p", PaneOpen: true, Since: now.Add(-time.Hour)}, true},
		{"closed pane", ReleaseTurn{PaneID: "p", Since: now}, true},
	} {
		if got := tc.turn.Freeable(now); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
