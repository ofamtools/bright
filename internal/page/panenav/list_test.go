package panenav

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestFacetsOfAPaneAreDecidedByItsRecord(t *testing.T) {
	it := Item{
		PaneID: "p1", Title: "Fix the running shoes page", Project: "Bright", Need: "2 msg",
		Record: domain.Record{ID: "p1", Kind: "pane", Props: map[string]any{
			"title": "Fix the running shoes page", "runStatus": "closed", "harness": "claude", "tags": []any{"old"},
		}},
	}
	for query, want := range map[string]bool{
		"!status:closed": false, "!#old": false, "!closed": false, "status:running": false,
		"status:closed": true, "#old": true, "!status:running": true,
		"project:bright": true, "!project:bright": false, "need:msg": true, "harness:claude shoes": true,
	} {
		matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "facet"), query)
		if got := matchesSearch(it, matcher); got != want {
			t.Errorf("%q matches: %v, want %v", query, got, want)
		}
	}
	if _, added := it.Record.Props["projectTitle"]; added {
		t.Error("the search wrote into the record of the pane")
	}
}
