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

func TestIsFinishedUnreadTurn(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  bool
	}{
		{"read", map[string]any{"unread": false, "status": "done", "harness": "claude"}, false},
		{"shell", map[string]any{"unread": true, "status": "done", "harness": "shell"}, false},
		{"working", map[string]any{"unread": true, "status": "working", "harness": "claude"}, false},
		{"running", map[string]any{"unread": true, "status": "running", "harness": "claude"}, false},
		{"done", map[string]any{"unread": true, "status": "done", "harness": "claude"}, true},
		{"answered", map[string]any{"unread": true, "status": "answered", "harness": "claude"}, true},
		{"empty_failed", map[string]any{"unread": true, "status": "failed", "harness": "claude", "response": "   "}, false},
		{"response_text", map[string]any{"unread": true, "status": "", "harness": "claude", "response": "hello"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := domain.Record{ID: "tr-1", Kind: "turn", Props: tc.props}
			if got := IsFinishedUnreadTurn(rec); got != tc.want {
				t.Fatalf("IsFinishedUnreadTurn(%+v) = %v, want %v", tc.props, got, tc.want)
			}
		})
	}
}
