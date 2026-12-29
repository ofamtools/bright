package dispatched

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func pane(id, parent, task string) domain.Record {
	return domain.Record{Kind: "pane", ID: id, Props: map[string]any{"title": id, "parentId": parent, "taskId": task}}
}

func alone(p domain.Record) domain.PipelineSlotGroup {
	return domain.PipelineSlotGroup{Key: p.ID, Panes: []domain.Record{p}}
}

func TestCollapseAgentSlots(t *testing.T) {
	idx := Index{
		tasks: map[string]domain.Record{
			"root": {Kind: "task", ID: "root", Props: map[string]any{}},
			"sub":  {Kind: "task", ID: "sub", Props: map[string]any{"parentId": "root"}},
		},
		dispatched: map[string]bool{"root": true},
	}
	run := domain.PipelineSlotGroup{Key: "run", RunID: "run", IsPipeline: true, ActiveIndex: 1,
		Panes: []domain.Record{pane("s1", "", "root"), pane("s2", "", "root")}}
	child := alone(pane("child", "s2", "sub"))
	for _, tc := range []struct {
		name   string
		slots  []domain.PipelineSlotGroup
		pinned map[string]string
		want   []string // the active pane of each slot
		stages string
	}{
		{"no dispatched task", []domain.PipelineSlotGroup{alone(pane("a", "", "")), alone(pane("shell", "a", ""))}, nil, []string{"a", "shell"}, ""},
		{"parent works on a dispatched task", []domain.PipelineSlotGroup{alone(pane("a", "", "root")), alone(pane("b", "a", ""))}, nil, []string{"a"}, "1/2"},
		{"child works on a subtask", []domain.PipelineSlotGroup{alone(pane("a", "", "")), alone(pane("b", "a", "sub"))}, nil, []string{"a"}, "1/2"},
		{"subtask without parentId", []domain.PipelineSlotGroup{alone(pane("a", "", "root")), alone(pane("b", "", "sub"))}, nil, []string{"a"}, "1/2"},
		{"a run keeps its active stage", []domain.PipelineSlotGroup{run, child}, nil, []string{"s2"}, "2/3"},
		{"a pinned pane is active", []domain.PipelineSlotGroup{run, child}, map[string]string{"run": "child"}, []string{"child"}, "3/3"},
	} {
		got := idx.CollapseAgentSlots(tc.slots, tc.pinned)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d slots, want %d", tc.name, len(got), len(tc.want))
			continue
		}
		for i, slot := range got {
			if slot.Primary().ID != tc.want[i] || slot.StageLabel() != tc.stages {
				t.Errorf("%s: slot %d shows %s %q, want %s %q", tc.name, i, slot.Primary().ID, slot.StageLabel(), tc.want[i], tc.stages)
			}
		}
	}
}
