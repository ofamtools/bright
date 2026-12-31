package mux

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMabuchiiSpawnEnvIncludesMabAndMabuchiiVars(t *testing.T) {
	got := mabuchiiSpawnEnv(SpawnOptions{
		ID:        "pane-1",
		TaskID:    "task-2",
		LaneID:    "lane-3",
		ProjectID: "proj-4",
	}, nil)
	for _, want := range []string{
		"MAB_PANE_ID=pane-1",
		"MAB_TASK_ID=task-2",
		"MAB_LANE_ID=lane-3",
		"MAB_PROJECT_ID=proj-4",
		"MABUCHII_PANE_ID=pane-1",
		"MABUCHII_TASK_ID=task-2",
		"MABUCHII_LANE_ID=lane-3",
		"MABUCHII_PROJECT_ID=proj-4",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("mabuchiiSpawnEnv missing %q in %v", want, got)
		}
	}
}

func TestHarnessFromRecord(t *testing.T) {
	h := HarnessFromRecord(domain.Record{
		Kind: "harness",
		ID:   "custom-agent",
		Props: map[string]any{
			"title":           "Custom Agent",
			"binary":          "my-agent",
			"model":           "fast",
			"interactiveArgs": "--chat",
			ModelArgsProp:     "--model {model}",
		},
	})
	if h.ID != "custom-agent" || h.Title != "Custom Agent" || h.Binary != "my-agent" || h.Model != "fast" || h.TakesModel != "--model {model}" {
		t.Fatalf("unexpected HarnessSpec: %+v", h)
	}
}
