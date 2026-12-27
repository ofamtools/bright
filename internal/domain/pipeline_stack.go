package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// PipelineSlotGroup collapses all panes sharing a non-empty pipeline runId into a single
// Agents tile slot while leaving standalone (non-pipeline) panes in their own 1-pane slots.
// Pure value object: all state transitions return updated copies.
type PipelineSlotGroup struct {
	Key         string   // runId for pipeline slots, or pane ID for standalone slots
	RunID       string   // non-empty when grouped by a pipeline run
	PipelineID  string   // pipelineId from the grouped panes, if present
	IsPipeline  bool     // true when RunID != ""
	Panes       []Record // ordered stage panes (len >= 1 for valid groups)
	ActiveIndex int      // 0 <= ActiveIndex < len(Panes)
}

// Primary returns the currently active stage pane for this slot.
func (g PipelineSlotGroup) Primary() Record {
	if len(g.Panes) == 0 {
		return Record{}
	}
	idx := g.ActiveIndex
	if idx < 0 || idx >= len(g.Panes) {
		idx = len(g.Panes) - 1
	}
	return g.Panes[idx]
}

// StageCount returns the number of panes stacked in this slot.
func (g PipelineSlotGroup) StageCount() int {
	return len(g.Panes)
}

// ActiveStageNumber returns the 1-based stage index for display (0 if empty).
func (g PipelineSlotGroup) ActiveStageNumber() int {
	if len(g.Panes) == 0 {
		return 0
	}
	idx := g.ActiveIndex
	if idx < 0 || idx >= len(g.Panes) {
		idx = len(g.Panes) - 1
	}
	return idx + 1
}

// StageLabel returns a compact stage indicator such as "2/3" for pipeline slots,
// or "" for standalone non-pipeline panes.
func (g PipelineSlotGroup) StageLabel() string {
	if !g.IsPipeline || len(g.Panes) == 0 {
		return ""
	}
	return fmt.Sprintf("%d/%d", g.ActiveStageNumber(), len(g.Panes))
}

// ContainsPane reports whether paneID is one of the panes in this slot.
func (g PipelineSlotGroup) ContainsPane(paneID string) bool {
	if paneID == "" {
		return false
	}
	for _, p := range g.Panes {
		if p.ID == paneID {
			return true
		}
	}
	return false
}

// SelectPane returns a copy focused on paneID if present in this slot.
func (g PipelineSlotGroup) SelectPane(paneID string) (PipelineSlotGroup, bool) {
	for i, p := range g.Panes {
		if p.ID == paneID {
			out := g
			out.ActiveIndex = i
			return out, true
		}
	}
	return g, false
}

// CycleStage returns a copy with ActiveIndex shifted by delta (wrapping around).
func (g PipelineSlotGroup) CycleStage(delta int) PipelineSlotGroup {
	n := len(g.Panes)
	if n <= 1 || delta == 0 {
		return g
	}
	out := g
	cur := g.ActiveIndex
	if cur < 0 || cur >= n {
		cur = n - 1
	}
	out.ActiveIndex = ((cur+delta)%n + n) % n
	return out
}

type indexedPane struct {
	rec Record
	seq int
}

// PipelineRunOf is the run that a pane belongs to: its own, or that of the pane it was opened
// from, so that a terminal which a stage opens stays in the slot of its run.
func PipelineRunOf(pane Record, byID map[string]Record) string {
	for range 8 { // a loop of parents ends too
		if run := strings.TrimSpace(pane.StringProp("runId")); run != "" {
			return run
		}
		parent, ok := byID[strings.TrimSpace(pane.StringProp("parentId"))]
		if !ok {
			return ""
		}
		pane = parent
	}
	return ""
}

// GroupPipelinePaneSlots groups panes sharing the same non-empty runId into a single
// PipelineSlotGroup while keeping non-pipeline panes as individual slots.
// Slot order follows the first occurrence of each runId or standalone pane.
// Within a pipeline slot, panes are ordered chronologically (oldest stage first) and
// ActiveIndex selects:
//  1. pinnedStageByRun[runId] if that pane is in the group,
//  2. otherwise the newest active stage (runStatus running or needs_input),
//  3. otherwise the newest stage. A terminal that a stage opened is shown only when pinned.
func GroupPipelinePaneSlots(panes []Record, pinnedStageByRun map[string]string) []PipelineSlotGroup {
	if len(panes) == 0 {
		return nil
	}
	type bucket struct {
		slotIdx int
		items   []indexedPane
	}
	runBuckets := make(map[string]*bucket)
	groups := make([]PipelineSlotGroup, 0, len(panes))
	byID := make(map[string]Record, len(panes))
	for _, pane := range panes {
		byID[pane.ID] = pane
	}

	for seq, pane := range panes {
		runID := PipelineRunOf(pane, byID)
		if runID == "" {
			groups = append(groups, PipelineSlotGroup{
				Key:         pane.ID,
				Panes:       []Record{pane},
				ActiveIndex: 0,
			})
			continue
		}
		b, ok := runBuckets[runID]
		if !ok {
			b = &bucket{slotIdx: len(groups)}
			runBuckets[runID] = b
			groups = append(groups, PipelineSlotGroup{
				Key:        runID,
				RunID:      runID,
				PipelineID: strings.TrimSpace(pane.StringProp("pipelineId")),
				IsPipeline: true,
			})
		} else if groups[b.slotIdx].PipelineID == "" {
			groups[b.slotIdx].PipelineID = strings.TrimSpace(pane.StringProp("pipelineId"))
		}
		b.items = append(b.items, indexedPane{rec: pane, seq: seq})
	}

	for runID, b := range runBuckets {
		slices.SortStableFunc(b.items, func(a, c indexedPane) int {
			if !a.rec.CreatedAt.IsZero() && !c.rec.CreatedAt.IsZero() {
				if d := a.rec.CreatedAt.Compare(c.rec.CreatedAt); d != 0 {
					return d
				}
			}
			return cmp.Compare(a.seq, c.seq)
		})
		ordered := make([]Record, len(b.items))
		for i, item := range b.items {
			ordered[i] = item.rec
		}
		g := &groups[b.slotIdx]
		g.Panes = ordered
		g.ActiveIndex = pickActivePipelineStage(ordered, pinnedStageByRun[runID])
	}
	return groups
}

func pickActivePipelineStage(panes []Record, pinnedPaneID string) int {
	if len(panes) == 0 {
		return 0
	}
	if pinnedPaneID != "" {
		for i, p := range panes {
			if p.ID == pinnedPaneID {
				return i
			}
		}
	}
	newest := -1
	for i := len(panes) - 1; i >= 0; i-- {
		if strings.TrimSpace(panes[i].StringProp("runId")) == "" {
			continue
		}
		newest = max(newest, i)
		st := strings.ToLower(strings.TrimSpace(panes[i].StringProp("runStatus")))
		if st == "running" || st == "needs_input" {
			return i
		}
	}
	if newest >= 0 {
		return newest
	}
	return len(panes) - 1
}

// CyclePipelineSlotStage cycles the stage inside groups[slotIdx] by delta and returns
// the updated group, the newly selected primary pane ID, and whether the active pane changed.
func CyclePipelineSlotStage(groups []PipelineSlotGroup, slotIdx, delta int) (PipelineSlotGroup, string, bool) {
	if slotIdx < 0 || slotIdx >= len(groups) {
		return PipelineSlotGroup{}, "", false
	}
	before := groups[slotIdx]
	after := before.CycleStage(delta)
	primary := after.Primary()
	return after, primary.ID, after.ActiveIndex != before.ActiveIndex
}

// FindPipelineSlotByPane locates the slot index and stage index containing paneID.
func FindPipelineSlotByPane(groups []PipelineSlotGroup, paneID string) (slotIdx, stageIdx int, ok bool) {
	if paneID == "" {
		return -1, -1, false
	}
	for si, g := range groups {
		for pi, p := range g.Panes {
			if p.ID == paneID {
				return si, pi, true
			}
		}
	}
	return -1, -1, false
}
