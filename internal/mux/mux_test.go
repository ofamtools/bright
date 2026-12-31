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

func TestMabuchiiSpawnEnvForHostInjectsDBAndSocket(t *testing.T) {
	fn := mabuchiiSpawnEnvForHost("/tmp/bright/bright.db", "/tmp/bright/bright.sock")
	got := fn(SpawnOptions{ID: "pane-7"}, nil)
	for _, want := range []string{
		"MAB_DB=/tmp/bright/bright.db",
		"MABUCHII_DB=/tmp/bright/bright.db",
		"MAB_SOCKET=/tmp/bright/bright.sock",
		"MABUCHII_SOCKET=/tmp/bright/bright.sock",
		"MAB_HOOK_SOCKET=/tmp/bright/bright.sock",
		"MABUCHII_HOOK_SOCKET=/tmp/bright/bright.sock",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
}

func TestMabuchiiSpawnEnvForHostSkipsMemoryDB(t *testing.T) {
	if got := normalizeHostDBPath(":memory:"); got != "" {
		t.Fatalf("normalizeHostDBPath(:memory:) = %q, want empty", got)
	}
	if got := normalizeHostDBPath("file:test?mode=memory"); got != "" {
		t.Fatalf("normalizeHostDBPath(file:...) = %q, want empty", got)
	}
}

func TestMabuchiiSpawnEnvForHostRespectsOverrides(t *testing.T) {
	fn := mabuchiiSpawnEnvForHost("/host/bright.db", "/host/bright.sock")

	// Explicit override with empty baseEnv omits host defaults for overridden keys.
	got := fn(SpawnOptions{
		ID:  "pane-8",
		Env: []string{"MABUCHII_DB=/custom/other.db", "MABUCHII_SOCKET=/custom/other.sock"},
	}, nil)
	for _, forbidden := range []string{
		"MAB_DB=/host/bright.db",
		"MABUCHII_DB=/host/bright.db",
		"MAB_SOCKET=/host/bright.sock",
		"MABUCHII_SOCKET=/host/bright.sock",
		"MAB_HOOK_SOCKET=/host/bright.sock",
		"MABUCHII_HOOK_SOCKET=/host/bright.sock",
	} {
		if slices.Contains(got, forbidden) {
			t.Errorf("override should suppress %q, got %v", forbidden, got)
		}
	}

	// Single-variant override with stale daemon baseEnv shadows the sibling var so domain.Env sees the override.
	base := []string{
		"MAB_DB=/host/bright.db",
		"MABUCHII_DB=/host/bright.db",
		"MAB_SOCKET=/host/bright.sock",
		"MABUCHII_SOCKET=/host/bright.sock",
		"MAB_HOOK_SOCKET=/host/bright.sock",
		"MABUCHII_HOOK_SOCKET=/host/bright.sock",
	}
	gotShadow := fn(SpawnOptions{
		ID:  "pane-9",
		Env: []string{"MAB_DB=/override/only-mab.db", "MABUCHII_SOCKET=/override/only-full.sock"},
	}, base)
	for _, want := range []string{
		"MABUCHII_DB=/override/only-mab.db",
		"MAB_SOCKET=/override/only-full.sock",
		"MAB_HOOK_SOCKET=/override/only-full.sock",
		"MABUCHII_HOOK_SOCKET=/override/only-full.sock",
	} {
		if !slices.Contains(gotShadow, want) {
			t.Errorf("expected sibling shadow %q in %v", want, gotShadow)
		}
	}
}
