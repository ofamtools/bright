package cli

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

// The agent playbook writes flags as --task-id and --lane-id.
func TestDashedFlagsReachTheirParameter(t *testing.T) {
	spec := catalog.ActionSpec{ID: "pane.spawn", Params: []catalog.ParamSpec{{Name: "taskId", Type: "ref"}, {Name: "laneId", Type: "ref"}}}
	got, _, err := parseFlags(spec, []string{"--task-id", "task-1", "--lane-id=lane-1"})
	if err != nil || got["taskId"] != "task-1" || got["laneId"] != "lane-1" {
		t.Fatalf("got %v (%v)", got, err)
	}
}
