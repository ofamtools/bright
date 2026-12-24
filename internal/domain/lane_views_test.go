package domain

import (
	"slices"
	"testing"
)

func TestLaneGroupingAutoDefaultsToWaveWhenRunning(t *testing.T) {
	idle := []Record{
		{ID: "l1", Kind: "lane", Props: map[string]any{"title": "A", "laneStatus": "done", "wave": "tier-1"}},
		{ID: "l2", Kind: "lane", Props: map[string]any{"title": "B", "laneStatus": "planned", "wave": "tier-2"}},
	}
	if got := ResolveLaneGrouping("auto", idle); got != LaneGroupTree {
		t.Fatalf("ResolveLaneGrouping(auto, idle) = %q, want %q", got, LaneGroupTree)
	}

	running := append(slices.Clone(idle), Record{
		ID: "l3", Kind: "lane", Props: map[string]any{"title": "C", "laneStatus": "running", "wave": "tier-3"},
	})
	if got := ResolveLaneGrouping("auto", running); got != LaneGroupWave {
		t.Fatalf("ResolveLaneGrouping(auto, running) = %q, want %q", got, LaneGroupWave)
	}
	if got := ResolveLaneGrouping("feature", running); got != LaneGroupFeature {
		t.Fatalf("ResolveLaneGrouping(feature, running) = %q, want %q", got, LaneGroupFeature)
	}
}

func TestLaneDualParentsWaveAndFeature(t *testing.T) {
	waveRoot := Record{
		ID: "w3", Kind: "lane",
		Props: map[string]any{"title": "Tier 3 Wave", "laneStatus": "running", "tags": []string{"lane", "wave:tier-3"}},
	}
	childA := Record{
		ID: "la", Kind: "lane",
		Props: map[string]any{"title": "Tasks Hub", "laneStatus": "running", "parentId": "w3", "tags": []string{"lane", "tasks", "agents"}},
	}
	childB := Record{
		ID: "lb", Kind: "lane",
		Props: map[string]any{"title": "Summary Agent", "laneStatus": "done", "wave": "tier-2", "feature": "summary"},
	}
	plain := Record{
		ID: "lc", Kind: "lane",
		Props: map[string]any{"title": "Misc", "laneStatus": "planned"},
	}
	lanes := []Record{waveRoot, childA, childB, plain}
	byID := laneMapByID(lanes)

	if got := LaneWaveParent(childA, byID); got != "wave:tier-3" {
		t.Errorf("childA wave parent = %q, want wave:tier-3", got)
	}
	if got := LaneWaveParent(childB, byID); got != "wave:tier-2" {
		t.Errorf("childB wave parent = %q, want wave:tier-2", got)
	}
	if got := LaneFeatureTags(childA, byID); !slices.Equal(got, []string{"agents", "tasks"}) {
		t.Errorf("childA feature tags = %v, want [agents tasks]", got)
	}
	if got := LaneFeatureTags(childB, byID); !slices.Equal(got, []string{"summary"}) {
		t.Errorf("childB feature tags = %v, want [summary]", got)
	}

	// Wave mode: running wave:tier-3 first, then wave:tier-2, then No Wave last.
	waveGroups := GroupLanes(lanes, LaneGroupWave)
	if len(waveGroups) != 3 {
		t.Fatalf("waveGroups = %d, want 3: %+v", len(waveGroups), waveGroups)
	}
	if waveGroups[0].Label != "wave:tier-3" || waveGroups[0].Running != 2 || waveGroups[0].Total != 2 {
		t.Errorf("waveGroups[0] = %+v, want wave:tier-3 (2 running / 2 total)", waveGroups[0])
	}
	if waveGroups[1].Label != "wave:tier-2" || waveGroups[1].Done != 1 || waveGroups[1].Total != 1 {
		t.Errorf("waveGroups[1] = %+v, want wave:tier-2 (1 done / 1 total)", waveGroups[1])
	}
	if waveGroups[2].Key != "" || waveGroups[2].Label != "No Wave" {
		t.Errorf("waveGroups[2] = %+v, want No Wave", waveGroups[2])
	}

	// Feature mode: childA has TWO feature tags (#agents, #tasks) and appears under BOTH!
	featGroups := GroupLanes(lanes, LaneGroupFeature)
	featLabels := make([]string, len(featGroups))
	for i, g := range featGroups {
		featLabels[i] = g.Label
	}
	for _, want := range []string{"#agents", "#tasks", "#summary", "Untagged"} {
		if !slices.Contains(featLabels, want) {
			t.Errorf("feature mode missing group %q in %v", want, featLabels)
		}
	}
	// Verify childA appears in both #agents and #tasks.
	inAgents, inTasks := false, false
	for _, g := range featGroups {
		for _, r := range g.Lanes {
			if r.ID == "la" && g.Feature == "agents" {
				inAgents = true
			}
			if r.ID == "la" && g.Feature == "tasks" {
				inTasks = true
			}
		}
	}
	if !inAgents || !inTasks {
		t.Errorf("multi-tag lane la must appear in both #agents (%v) and #tasks (%v)", inAgents, inTasks)
	}

	// Both mode: displays Wave + Feature dual-parent headings.
	bothGroups := GroupLanes(lanes, LaneGroupBoth)
	foundDual := false
	for _, g := range bothGroups {
		if g.Wave == "wave:tier-3" && g.Feature == "tasks" && g.Label == "wave:tier-3 · #tasks" {
			foundDual = true
		}
	}
	if !foundDual {
		t.Errorf("both mode missing dual-parent group wave:tier-3 · #tasks: %+v", bothGroups)
	}

	// CollectLaneTags & FilterLanesByTag.
	tags := CollectLaneTags(lanes)
	if !slices.Equal(tags, []string{"agents", "summary", "tasks", "wave:tier-2", "wave:tier-3"}) {
		t.Errorf("CollectLaneTags = %v", tags)
	}
	onlyTasks := FilterLanesByTag(lanes, "tasks")
	if len(onlyTasks) != 1 || onlyTasks[0].ID != "la" {
		t.Errorf("FilterLanesByTag(tasks) = %v, want [la]", onlyTasks)
	}
	onlyWave3 := FilterLanesByTag(lanes, "wave:tier-3")
	if len(onlyWave3) != 2 {
		t.Errorf("FilterLanesByTag(wave:tier-3) len = %d, want 2", len(onlyWave3))
	}
}
